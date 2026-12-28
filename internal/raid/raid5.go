package raid

import (
	"fmt"

	"github.com/sirupsen/logrus"
)

// RAID5Controller stripes data with one rotating parity chunk per stripe. The
// parity is the XOR of the data chunks, so any single disk can be lost.
type RAID5Controller struct {
	disks    []*Disk
	stripeSz int
}

func NewRAID5Controller(diskCount, stripeSz int) (*RAID5Controller, error) {
	if diskCount < 3 {
		return nil, fmt.Errorf("RAID5 requires at least 3 disks (2 data + 1 parity). Provided: %d", diskCount)
	}
	if stripeSz <= 0 {
		return nil, fmt.Errorf("stripe size (chunk unit size) must be greater than 0. Provided: %d", stripeSz)
	}

	disks := make([]*Disk, diskCount)
	for i := range disks {
		disks[i] = &Disk{ID: i} // Assign an ID to each disk
	}
	return &RAID5Controller{
		disks:    disks,
		stripeSz: stripeSz,
	}, nil
}

// dataShards returns the number of data chunks in each stripe.
func (r *RAID5Controller) dataShards() int {
	return len(r.disks) - 1
}

// parityDisk returns the disk that holds the parity of a stripe. It rotates so
// that no single disk takes every parity write.
func (r *RAID5Controller) parityDisk(stripeIdx int) int {
	return stripeIdx % len(r.disks)
}

// xorInto XORs src into dst byte by byte.
func xorInto(dst, src []byte) {
	for i := range dst {
		dst[i] ^= src[i]
	}
}

// Write writes data starting at the logical byte offset. It splits the input at
// stripe boundaries, so neither the offset nor the length has to be aligned.
func (r *RAID5Controller) Write(data []byte, offset int) error {
	if offset < 0 {
		return fmt.Errorf("write offset must be non-negative")
	}
	if failed := failedDisks(r.disks); len(failed) > 1 {
		return fmt.Errorf("RAID5: too many failed disks (%v) to write", failed)
	}

	bytesPerFullStripe := r.stripeSz * r.dataShards()

	for written := 0; written < len(data); {
		stripeIdx := (offset + written) / bytesPerFullStripe
		offsetInStripe := (offset + written) % bytesPerFullStripe
		n := min(bytesPerFullStripe-offsetInStripe, len(data)-written)

		if err := r.writeStripe(stripeIdx, offsetInStripe, data[written:written+n]); err != nil {
			return err
		}
		written += n
	}
	return nil
}

// writeStripe writes data that fits inside one stripe. A partial write is a
// read-modify-write: the rest of the stripe is read back first, because the new
// parity covers every data chunk.
func (r *RAID5Controller) writeStripe(stripeIdx, offsetInStripe int, data []byte) error {
	for _, disk := range r.disks {
		disk.grow(stripeIdx+1, r.stripeSz)
	}

	stripe := make([]byte, r.stripeSz*r.dataShards())
	if len(data) < len(stripe) {
		current, err := r.readStripe(stripeIdx)
		if err != nil {
			return err
		}
		stripe = current
	}
	copy(stripe[offsetInStripe:], data)

	parityDiskIdx := r.parityDisk(stripeIdx)
	parity := make([]byte, r.stripeSz)
	next := 0
	for d, disk := range r.disks {
		if d == parityDiskIdx {
			continue
		}
		chunk := stripe[next : next+r.stripeSz : next+r.stripeSz]
		next += r.stripeSz

		xorInto(parity, chunk)
		if !disk.failed { // a failed disk's chunk is still covered by the parity
			disk.Data[stripeIdx] = chunk
		}
	}
	if disk := r.disks[parityDiskIdx]; !disk.failed {
		disk.Data[stripeIdx] = parity
	}

	logrus.Debugf("[RAID5] stripe %d written - parityDisk: %d, parity: %v", stripeIdx, parityDiskIdx, parity)
	return nil
}

// readStripe returns the logical data of one stripe. If one chunk is missing, it
// is rebuilt as the XOR of all the others, which works for data and parity alike.
func (r *RAID5Controller) readStripe(stripeIdx int) ([]byte, error) {
	chunks := make([][]byte, len(r.disks))
	missing := []int{}
	for d, disk := range r.disks {
		chunks[d] = disk.chunk(stripeIdx)
		if chunks[d] == nil {
			missing = append(missing, d)
		}
	}

	if len(missing) > 1 {
		return nil, fmt.Errorf("multiple disk failures (%v) detected in stripe %d. Data unrecoverable", missing, stripeIdx)
	}
	if len(missing) == 1 {
		rebuilt := make([]byte, r.stripeSz)
		for d, chunk := range chunks {
			if d != missing[0] {
				xorInto(rebuilt, chunk)
			}
		}
		chunks[missing[0]] = rebuilt
		logrus.Debugf("[RAID5] Reconstructed chunk for disk %d in stripe %d", missing[0], stripeIdx)
	}

	stripe := make([]byte, 0, r.stripeSz*r.dataShards())
	for d, chunk := range chunks {
		if d != r.parityDisk(stripeIdx) {
			stripe = append(stripe, chunk...)
		}
	}
	return stripe, nil
}

func (r *RAID5Controller) Read(start, length int) ([]byte, error) {
	if start < 0 || length < 0 {
		return nil, fmt.Errorf("read start and length must be non-negative")
	}

	if len(r.disks) < 3 {
		return nil, fmt.Errorf("RAID5 requires at least 3 disks, got %d", len(r.disks))
	}
	if r.stripeSz <= 0 {
		return nil, fmt.Errorf("stripe size (chunk unit size) must be greater than 0")
	}

	bytesPerFullStripe := r.stripeSz * r.dataShards()

	if bytesPerFullStripe == 0 {
		return nil, fmt.Errorf("invalid RAID5 configuration: bytes per full stripe is zero (check StripeSz or diskCount)")
	}

	// Determine the maximum logical stripe index that has ever been written across the array.
	// This should not be limited by a single failed disk's zero length, as data can be reconstructed.
	maxWrittenLogicalStripeIdx := -1
	for _, disk := range r.disks {
		maxWrittenLogicalStripeIdx = max(maxWrittenLogicalStripeIdx, disk.rows-1)
	}

	// If maxWrittenLogicalStripeIdx is still -1, it means no data has been written at all.
	if maxWrittenLogicalStripeIdx == -1 {
		return []byte{}, fmt.Errorf("no data has been written to the RAID array yet to read from")
	}

	totalDataStored := (maxWrittenLogicalStripeIdx + 1) * bytesPerFullStripe

	// Adjust read range to not exceed available data
	if start >= totalDataStored {
		return nil, fmt.Errorf("read start offset %d is beyond total data stored %d", start, totalDataStored)
	}
	if start+length > totalDataStored {
		logrus.Warnf("Read request for %d bytes starting at %d exceeds total data stored %d. Truncating read length to %d.",
			length, start, totalDataStored, totalDataStored-start)
		length = totalDataStored - start
	}
	if length <= 0 { // After truncation, length might become 0 or negative
		return []byte{}, nil
	}

	// Determine the first and last logical stripe indices involved in the read
	startStripeIdx := start / bytesPerFullStripe
	endStripeIdx := (start + length - 1) / bytesPerFullStripe

	// Determine the offset within the starting stripe and the length within the ending stripe
	startOffsetInFirstStripe := start % bytesPerFullStripe
	endOffsetInLastStripe := (start + length - 1) % bytesPerFullStripe

	result := make([]byte, 0, length) // Pre-allocate capacity for the result

	// Iterate through each required stripe
	for currentStripeIdx := startStripeIdx; currentStripeIdx <= endStripeIdx; currentStripeIdx++ {
		currentStripeLogicalData, err := r.readStripe(currentStripeIdx)
		if err != nil {
			return nil, err
		}

		startCopyOffset := 0
		endCopyOffset := len(currentStripeLogicalData) // Default to full stripe length

		if currentStripeIdx == startStripeIdx {
			startCopyOffset = startOffsetInFirstStripe
		}
		if currentStripeIdx == endStripeIdx {
			endCopyOffset = endOffsetInLastStripe + 1 // +1 because slice end index is exclusive
		}

		if startCopyOffset < 0 {
			startCopyOffset = 0
		}
		if endCopyOffset > len(currentStripeLogicalData) {
			endCopyOffset = len(currentStripeLogicalData)
		}

		if startCopyOffset < endCopyOffset {
			dataToAppend := currentStripeLogicalData[startCopyOffset:endCopyOffset]
			result = append(result, dataToAppend...)
		}
	}

	if len(result) > length {
		result = result[:length]
	}

	return result, nil
}

func (r *RAID5Controller) ClearDisk(index int) error {
	if index < 0 || index >= len(r.disks) {
		return fmt.Errorf("disk index %d out of bounds for %d disks", index, len(r.disks))
	}

	r.disks[index].fail()
	logrus.Infof("Disk %d has been cleared (simulating failure).", index)
	return nil
}

func Raid5SimulationFlow(input string, diskCount int, stripeSz int, clearTarget int) {
	raid, err := NewRAID5Controller(diskCount, stripeSz)
	if err != nil {
		logrus.Errorf("[RAID5] Init Raid5 controller failed: %v", err)
		return
	}
	err = raid.Write([]byte(input), initialOffset)
	if err != nil {
		logrus.Errorf("[RAID5] Write failed: %v", err)
		return
	}
	logrus.Infof("[RAID5] Write done: %s", input)

	// First read
	output, err := raid.Read(0, len(input))
	if err != nil {
		logrus.Errorf("[RAID5] Read failed: %v", err)
	} else {
		logrus.Infof("[RAID5] Recovered string before clear: %s", string(output))
	}

	// Clear disk
	err = raid.ClearDisk(clearTarget)
	if err != nil {
		logrus.Errorf("[RAID5] ClearDisk failed: %v", err)
		return
	}
	logrus.Infof("[RAID5] Disk %d cleared", clearTarget)

	// Read again
	output, err = raid.Read(0, len(input))
	if err != nil {
		logrus.Errorf("[RAID5] Read failed after clear: %v", err)
	} else {
		logrus.Infof("[RAID5] Recovered string after clear: %s", string(output))
	}
}
