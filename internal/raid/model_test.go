package raid

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

// TestRandomOperations_MatchPlainBuffer runs random writes, reads and tolerable
// disk failures, and compares every read with a plain byte slice.
func TestRandomOperations_MatchPlainBuffer(t *testing.T) {
	level := logrus.GetLevel()
	logrus.SetLevel(logrus.ErrorLevel)
	defer logrus.SetLevel(level)

	const (
		capacity = 200
		runs     = 50
		steps    = 60
	)

	arrays := []struct {
		name     string
		newArray func(stripeSz int) (RAIDController, error)
		// failures picks disks that the level can lose together.
		failures func(rng *rand.Rand) []int
	}{
		{"RAID0", func(sz int) (RAIDController, error) { return NewRAID0Controller(3, sz), nil },
			func(*rand.Rand) []int { return nil }},
		{"RAID1", func(sz int) (RAIDController, error) { return NewRAID1Controller(3, sz) },
			func(rng *rand.Rand) []int { return rng.Perm(3)[:2] }},
		{"RAID10", func(sz int) (RAIDController, error) { return NewRAID10Controller(6, sz) },
			func(rng *rand.Rand) []int { return []int{rng.Intn(2), 2 + rng.Intn(2), 4 + rng.Intn(2)} }},
		{"RAID5", func(sz int) (RAIDController, error) { return NewRAID5Controller(5, sz) },
			func(rng *rand.Rand) []int { return rng.Perm(5)[:1] }},
		{"RAID6", func(sz int) (RAIDController, error) { return NewRAID6Controller(6, sz) },
			func(rng *rand.Rand) []int { return rng.Perm(6)[:2] }},
	}

	for _, a := range arrays {
		for _, stripeSz := range []int{1, 3, 8} {
			t.Run(fmt.Sprintf("%s/stripe%d", a.name, stripeSz), func(t *testing.T) {
				for seed := int64(0); seed < runs; seed++ {
					rng := rand.New(rand.NewSource(seed))
					r, err := a.newArray(stripeSz)
					if !assert.NoError(t, err) {
						return
					}

					// Fill the array first so that every read below is in range.
					want := make([]byte, capacity)
					rng.Read(want)
					if !assert.NoError(t, r.Write(want, 0)) {
						return
					}

					toFail := a.failures(rng)
					for step := 0; step < steps; step++ {
						if len(toFail) > 0 && rng.Intn(10) == 0 {
							if !assert.NoError(t, r.ClearDisk(toFail[0])) {
								return
							}
							toFail = toFail[1:]
						}

						offset := rng.Intn(capacity)
						data := make([]byte, rng.Intn(capacity-offset+1))
						rng.Read(data)
						if !assert.NoError(t, r.Write(data, offset), "seed %d step %d", seed, step) {
							return
						}
						copy(want[offset:], data)

						start := rng.Intn(capacity)
						length := 1 + rng.Intn(capacity-start)
						got, err := r.Read(start, length)
						if !assert.NoError(t, err, "seed %d step %d", seed, step) ||
							!assert.Equal(t, want[start:start+length], got, "seed %d step %d", seed, step) {
							return
						}
					}
				}
			})
		}
	}
}
