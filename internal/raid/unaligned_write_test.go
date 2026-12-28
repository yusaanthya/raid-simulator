package raid

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// parityArrays builds the levels whose writes go through a whole stripe.
var parityArrays = map[string]func(t *testing.T, stripeSz int) RAIDController{
	"RAID5": func(t *testing.T, stripeSz int) RAIDController {
		r, err := NewRAID5Controller(3, stripeSz)
		assert.NoError(t, err)
		return r
	},
	"RAID6": func(t *testing.T, stripeSz int) RAIDController {
		r, err := NewRAID6Controller(4, stripeSz)
		assert.NoError(t, err)
		return r
	},
}

func TestParityRAID_UnalignedWrite(t *testing.T) {
	const initial = "ABCDEFGHIJKLMNOP"

	// Every array here has 2 data chunks per stripe.
	tests := []struct {
		name     string
		stripeSz int
		offset   int
		data     string
		want     string
	}{
		{"FullStripeLengthFromMidStripe", 1, 1, "xy", "AxyDEFGHIJKLMNOP"},
		{"ShortWriteAcrossTwoStripes", 4, 6, "wxyz", "ABCDEFwxyzKLMNOP"},
		{"HeadFullStripeAndTail", 2, 3, "stuvwxyz", "ABCstuvwxyzLMNOP"},
		{"InsideOneStripe", 4, 9, "xy", "ABCDEFGHIxyLMNOP"},
	}

	for level, newArray := range parityArrays {
		for _, tt := range tests {
			t.Run(level+"/"+tt.name, func(t *testing.T) {
				r := newArray(t, tt.stripeSz)
				assert.NoError(t, r.Write([]byte(initial), 0))
				assert.NoError(t, r.Write([]byte(tt.data), tt.offset))

				got, err := r.Read(0, len(initial))
				assert.NoError(t, err)
				assert.Equal(t, tt.want, string(got))
			})
		}
	}
}

func TestParityRAID_NegativeWriteOffset(t *testing.T) {
	for level, newArray := range parityArrays {
		t.Run(level, func(t *testing.T) {
			assert.Error(t, newArray(t, 4).Write([]byte("A"), -1))
		})
	}
}
