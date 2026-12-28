package raid

import (
	"fmt"

	"github.com/klauspost/reedsolomon"
	"github.com/sirupsen/logrus"
	"github.com/yusaanthya/raid-simulator/internal/rsutil" // Ensure correct import path
)

// RAID6Controller implements the RAIDController interface for RAID 6.
type RAID6Controller struct {
	disks    []*Disk
	stripeSz int

	encoder          reedsolomon.Encoder    // Reed-Solomon encoder instance (for Encode/Reconstruct)
	encoderExtension reedsolomon.Extensions // Reed-Solomon Extensions instance (for DataShards/ParityShards)
}

// NewRAID6Controller creates and initializes a new RAID6Controller.
// It requires at least 4 disks (2 data + 2 parity) for RAID6 to be fault-tolerant.
// stripeSz must be greater than 0.
func NewRAID6Controller(diskCount, stripeSz int) (*RAID6Controller, error) {
	if diskCount < 4 {
		return nil, fmt.Errorf("RAID6 requires at least 4 disks (2 data + 2 parity). Provided: %d", diskCount)
	}
	if stripeSz <= 0 {
		return nil, fmt.Errorf("stripe size (chunk unit size) must be greater than 0. Provided: %d", stripeSz)
	}

	disks := make([]*Disk, diskCount)
	for i := range disks {
		disks[i] = &Disk{ID: i}
	}

	numDataShards := diskCount - 2 // RAID6 has 2 parity shards
	numParityShards := 2           // RAID6 consistently has 2 parity shards

	enc, err := reedsolomon.New(numDataShards, numParityShards)
	if err != nil {
		return nil, fmt.Errorf("failed to create reedsolomon encoder for RAID6: %w", err)
	}
	encEx, ok := enc.(reedsolomon.Extensions)
	if !ok {
		return nil, fmt.Errorf("reedsolomon encoder does not implement Extensions interface")
	}

	return &RAID6Controller{
		disks:            disks,
		stripeSz:         stripeSz,
		encoder:          enc,
		encoderExtension: encEx,
	}, nil
}

// dataShards returns the number of data chunks in each stripe.
func (r *RAID6Controller) dataShards() int {
	return r.encoderExtension.DataShards()
}

// Write writes data starting at the logical byte offset. It splits the input at
// stripe boundaries, so neither the offset nor the length has to be aligned.
func (r *RAID6Controller) Write(data []byte, offset int) error {
	if offset < 0 {
		return fmt.Errorf("write offset must be non-negative")
	}
	if failed := failedDisks(r.disks); len(failed) > r.encoderExtension.ParityShards() {
		return fmt.Errorf("RAID6: too many failed disks (%v) to write", failed)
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
//
// Shard i is stored on disk i, so the last two disks always hold the parity.
// TODO: rotate the parity disks, as RAID5 does.
func (r *RAID6Controller) writeStripe(stripeIdx, offsetInStripe int, data []byte) error {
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

	shards, err := rsutil.EncodeStripeShards(stripe, r.stripeSz, r.encoder, r.dataShards(), r.encoderExtension.ParityShards())
	if err != nil {
		return fmt.Errorf("RAID6: failed to encode shards for stripe %d: %w", stripeIdx, err)
	}
	for d, disk := range r.disks {
		if !disk.failed { // a failed disk's shard is still covered by the others
			disk.Data[stripeIdx] = shards[d]
		}
	}

	logrus.Debugf("[RAID6] stripe %d written - parity: %v", stripeIdx, shards[r.dataShards():])
	return nil
}

// readStripe returns the logical data of one stripe, reconstructing up to two
// missing shards.
func (r *RAID6Controller) readStripe(stripeIdx int) ([]byte, error) {
	shards := make([][]byte, len(r.disks))
	for d, disk := range r.disks {
		shards[d] = disk.chunk(stripeIdx) // nil marks a missing shard for the reedsolomon library
	}

	if err := rsutil.ReconstructStripeShards(shards, r.encoder, r.encoderExtension.ParityShards()); err != nil {
		return nil, fmt.Errorf("RAID6: failed to reconstruct data for stripe %d: %w", stripeIdx, err)
	}

	stripe := make([]byte, 0, r.stripeSz*r.dataShards())
	for _, shard := range shards[:r.dataShards()] {
		stripe = append(stripe, shard...)
	}
	return stripe, nil
}

func (r *RAID6Controller) Read(start, length int) ([]byte, error) {
	if start < 0 || length < 0 {
		return nil, fmt.Errorf("read start and length must be non-negative")
	}

	if len(r.disks) < 4 { // RAID6 requires a minimum of 4 disks
		return nil, fmt.Errorf("RAID6 requires at least 4 disks, got %d", len(r.disks))
	}
	if r.stripeSz <= 0 {
		return nil, fmt.Errorf("stripe size (chunk unit unit size) must be greater than 0")
	}

	bytesPerFullStripe := r.stripeSz * r.dataShards()

	if bytesPerFullStripe == 0 {
		return nil, fmt.Errorf("invalid RAID6 configuration: bytes per full stripe is zero (check stripeSz or diskCount)")
	}

	maxWrittenLogicalStripeIdx := -1
	for _, disk := range r.disks {
		maxWrittenLogicalStripeIdx = max(maxWrittenLogicalStripeIdx, disk.rows-1)
	}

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

	startStripeIdx := start / bytesPerFullStripe
	endStripeIdx := (start + length - 1) / bytesPerFullStripe

	startOffsetInFirstStripe := start % bytesPerFullStripe
	endOffsetInLastStripe := (start + length - 1) % bytesPerFullStripe

	result := make([]byte, 0, length)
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

// ClearDisk simulates a disk failure by clearing the data on the specified disk.
func (r *RAID6Controller) ClearDisk(index int) error {
	if index < 0 || index >= len(r.disks) {
		return fmt.Errorf("disk index %d out of bounds for %d disks", index, len(r.disks))
	}

	r.disks[index].fail()
	logrus.Infof("Disk %d has been cleared (simulating failure).", index)
	return nil
}

// Raid6SimulationFlow is a helper function to simulate a write, clear, and read cycle for RAID6.
// This function is typically placed in a _test.go file or a separate simulation package.
// For demonstration, it's included here.
func Raid6SimulationFlow(input string, diskCount int, stripeSz int, clearTargets []int) {
	initialOffset := 0

	raid, err := NewRAID6Controller(diskCount, stripeSz)
	if err != nil {
		logrus.Errorf("[RAID6] Init Raid6 controller failed: %v", err)
		return // Exit if controller initialization fails
	}
	err = raid.Write([]byte(input), initialOffset)
	if err != nil {
		logrus.Errorf("[RAID6] Write failed: %v", err)
		return // Exit if write fails
	}
	logrus.Infof("[RAID6] Write done: %s", input)

	// First read
	output, err := raid.Read(0, len(input))
	if err != nil {
		logrus.Errorf("[RAID6] Read failed: %v", err)
	} else {
		logrus.Infof("[RAID6] Recovered string before clear: %s", string(output))
	}

	// Clear disks (can clear multiple for RAID6)
	for _, target := range clearTargets {
		err = raid.ClearDisk(target)
		if err != nil {
			logrus.Errorf("[RAID6] ClearDisk failed for disk %d: %v", target, err)
			return
		}
		logrus.Infof("[RAID6] Disk %d cleared", target)
	}

	// Read again after clearing disks
	output, err = raid.Read(0, len(input))
	if err != nil {
		logrus.Errorf("[RAID6] Read failed after clear: %v", err)
	} else {
		logrus.Infof("[RAID6] Recovered string after clear: %s", string(output))
	}
}
