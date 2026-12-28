package raid

import "github.com/sirupsen/logrus"

const (
	initialOffset = 0
)

type RaidType string

var (
	RaidTypeRaid0  RaidType = "raid0"
	RaidTypeRaid1  RaidType = "raid1"
	RaidTypeRaid10 RaidType = "raid10"
	RaidTypeRaid5  RaidType = "raid5"
	RaidTypeRaid6  RaidType = "raid6"
)

// Simulate single Disk
type Disk struct {
	ID   int
	Data [][]byte // keep the data structure as [][]byte to simulate unit stripe/block

	// failed stays set once the disk is lost. Without it, a disk refilled by a
	// later write would look healthy while its older chunks are gone.
	failed bool
	// rows counts the chunks the disk should hold, including while it is failed.
	rows int
}

// grow extends the disk to the given number of rows with zeroed chunks. A failed
// disk only records the new size.
func (d *Disk) grow(rows, chunkSz int) {
	d.rows = max(d.rows, rows)
	for !d.failed && len(d.Data) < rows {
		d.Data = append(d.Data, make([]byte, chunkSz))
	}
}

// fail marks the disk as failed and drops its data.
func (d *Disk) fail() {
	d.failed = true
	d.Data = [][]byte{}
}

// failedDisks returns the IDs of the failed disks.
func failedDisks(disks []*Disk) []int {
	var failed []int
	for _, disk := range disks {
		if disk.failed {
			failed = append(failed, disk.ID)
		}
	}
	return failed
}

// chunk returns the chunk stored at row, or nil if the disk does not have it.
func (d *Disk) chunk(row int) []byte {
	if d.failed || row >= len(d.Data) {
		return nil
	}
	return d.Data[row]
}

// Base RAIDController
type RAIDController interface {
	Write(data []byte, offset int) error
	Read(start, length int) ([]byte, error)
	ClearDisk(index int) error
}

var (
	_ RAIDController = (*RAID0Controller)(nil)
	_ RAIDController = (*RAID1Controller)(nil)
	_ RAIDController = (*RAID10Controller)(nil)
	_ RAIDController = (*RAID5Controller)(nil)
	_ RAIDController = (*RAID6Controller)(nil)
)

func RunRAIDSimulation(raidType RaidType, input string) {
	switch raidType {
	case RaidTypeRaid0:
		diskCount := 3
		stripeSz := 4
		clearTarget := 1
		Raid0SimulationFlow(input, diskCount, stripeSz, clearTarget)
	case RaidTypeRaid1:
		diskCount := 2
		stripeSz := 1
		clearTarget := 0
		Raid1SimulationFlow(input, diskCount, stripeSz, clearTarget)
	case RaidTypeRaid10:
		totalDisks := 4
		stripeSz := 4
		clearTarget := 2
		Raid10SimulationFlow(input, totalDisks, stripeSz, clearTarget)
	case RaidTypeRaid5:
		totalDisks := 3
		stripeSz := 1
		clearTarget := 0
		Raid5SimulationFlow(input, totalDisks, stripeSz, clearTarget)
	case RaidTypeRaid6:
		totalDisks := 4
		stripeSz := 1
		clearTarget := []int{0, 1}
		Raid6SimulationFlow(input, totalDisks, stripeSz, clearTarget)
	default:
		logrus.Warnf("Unsupported RAID type: %s", raidType)
	}
}
