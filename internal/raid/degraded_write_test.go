package raid

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func newRAID0(t *testing.T) RAIDController { return NewRAID0Controller(3, 2) }

func newRAID1(t *testing.T) RAIDController {
	r, err := NewRAID1Controller(2, 2)
	assert.NoError(t, err)
	return r
}

func newRAID10(t *testing.T) RAIDController {
	r, err := NewRAID10Controller(4, 2)
	assert.NoError(t, err)
	return r
}

func newRAID5(t *testing.T) RAIDController {
	r, err := NewRAID5Controller(3, 2)
	assert.NoError(t, err)
	return r
}

func newRAID6(t *testing.T) RAIDController {
	r, err := NewRAID6Controller(4, 2)
	assert.NoError(t, err)
	return r
}

// A failed disk used to be refilled with zeroed chunks by the next write, after
// which it counted as healthy and its zeros were read back as data.
func TestDegradedWrite_KeepsData(t *testing.T) {
	const initial = "ABCDEFGHIJKLMNOP"

	arrays := []struct {
		name     string
		newArray func(t *testing.T) RAIDController
		failures [][]int
	}{
		{"RAID1", newRAID1, [][]int{{0}, {1}}},
		{"RAID10", newRAID10, [][]int{{0}, {1}, {2}, {3}, {0, 2}, {1, 2}, {0, 3}, {1, 3}}},
		{"RAID5", newRAID5, [][]int{{0}, {1}, {2}}},
		{"RAID6", newRAID6, [][]int{{0}, {1}, {2}, {3}, {0, 1}, {0, 2}, {0, 3}, {1, 2}, {1, 3}, {2, 3}}},
	}
	writes := []struct {
		name   string
		offset int
		data   string
		want   string
	}{
		{"Overwrite", 5, "xyz", "ABCDExyzIJKLMNOP"},
		{"Append", 16, "wxyz", "ABCDEFGHIJKLMNOPwxyz"},
		{"FullStripe", 4, "wxyz", "ABCDwxyzIJKLMNOP"},
	}

	for _, a := range arrays {
		for _, failed := range a.failures {
			for _, w := range writes {
				t.Run(a.name+"/"+w.name, func(t *testing.T) {
					r := a.newArray(t)
					assert.NoError(t, r.Write([]byte(initial), 0))
					for _, d := range failed {
						assert.NoError(t, r.ClearDisk(d))
					}
					assert.NoError(t, r.Write([]byte(w.data), w.offset))

					got, err := r.Read(0, len(w.want))
					assert.NoError(t, err)
					assert.Equal(t, w.want, string(got), "failed disks %v", failed)
				})
			}
		}
	}
}

// snapshot copies the state of every disk in the array.
func snapshot(t *testing.T, r RAIDController) []Disk {
	var disks []*Disk
	switch c := r.(type) {
	case *RAID0Controller:
		disks = c.disks
	case *RAID1Controller:
		disks = c.disks
	case *RAID10Controller:
		for _, mirror := range c.mirrors {
			disks = append(disks, mirror...)
		}
	case *RAID5Controller:
		disks = c.disks
	case *RAID6Controller:
		disks = c.disks
	default:
		t.Fatalf("unknown controller %T", r)
	}

	state := make([]Disk, len(disks))
	for i, disk := range disks {
		state[i] = *disk
		state[i].Data = make([][]byte, len(disk.Data))
		for row, chunk := range disk.Data {
			state[i].Data[row] = append([]byte{}, chunk...)
		}
	}
	return state
}

// With more failures than the level tolerates, a write must be refused, must
// change nothing and must not make the lost data look readable again.
func TestWrite_RefusedBeyondFaultTolerance(t *testing.T) {
	tests := []struct {
		name     string
		newArray func(t *testing.T) RAIDController
		failed   []int
	}{
		{"RAID0", newRAID0, []int{1}},
		{"RAID1", newRAID1, []int{0, 1}},
		{"RAID10FirstPair", newRAID10, []int{0, 1}},
		{"RAID10SecondPair", newRAID10, []int{2, 3}},
		{"RAID5", newRAID5, []int{0, 1}},
		{"RAID6", newRAID6, []int{0, 1, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := tt.newArray(t)
			assert.NoError(t, r.Write([]byte("ABCDEFGHIJKL"), 0))
			for _, d := range tt.failed {
				assert.NoError(t, r.ClearDisk(d))
			}
			before := snapshot(t, r)

			assert.Error(t, r.Write([]byte("w"), 0), "partial write")
			assert.Error(t, r.Write([]byte("abcdefghijkl"), 0), "full-stripe write")
			assert.Error(t, r.Write([]byte("wxyz"), 40), "write past the end")
			assert.Equal(t, before, snapshot(t, r), "a refused write must change nothing")

			got, err := r.Read(0, 12)
			assert.Error(t, err)
			assert.Nil(t, got)
		})
	}
}

func TestRead_AllDisksFailed(t *testing.T) {
	arrays := map[string]struct {
		newArray func(t *testing.T) RAIDController
		disks    int
	}{
		"RAID0":  {newRAID0, 3},
		"RAID1":  {newRAID1, 2},
		"RAID10": {newRAID10, 4},
		"RAID5":  {newRAID5, 3},
		"RAID6":  {newRAID6, 4},
	}

	for name, a := range arrays {
		t.Run(name, func(t *testing.T) {
			r := a.newArray(t)
			assert.NoError(t, r.Write([]byte("ABCDEFGH"), 0))
			for d := 0; d < a.disks; d++ {
				assert.NoError(t, r.ClearDisk(d))
			}

			_, err := r.Read(0, 8)
			assert.Error(t, err)
		})
	}
}

// A write that skips ahead leaves a gap. The gap reads as zeros, as on a new
// disk, and must not be reported as a disk failure.
func TestRead_GapBeforeSparseWrite(t *testing.T) {
	arrays := map[string]func(t *testing.T) RAIDController{
		"RAID0": newRAID0, "RAID1": newRAID1, "RAID10": newRAID10, "RAID5": newRAID5, "RAID6": newRAID6,
	}

	for name, newArray := range arrays {
		t.Run(name, func(t *testing.T) {
			r := newArray(t)
			assert.NoError(t, r.Write([]byte("Z"), 15))

			got, err := r.Read(0, 16)
			assert.NoError(t, err)
			assert.Equal(t, append(make([]byte, 15), 'Z'), got)
		})
	}
}

func TestWrite_NegativeOffset(t *testing.T) {
	arrays := map[string]func(t *testing.T) RAIDController{
		"RAID0": newRAID0, "RAID1": newRAID1, "RAID10": newRAID10,
	}

	for name, newArray := range arrays {
		t.Run(name, func(t *testing.T) {
			// Smaller than a chunk, so that the division rounds it to chunk 0.
			assert.EqualError(t, newArray(t).Write([]byte("A"), -1), "write offset must be non-negative")
		})
	}
}
