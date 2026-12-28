package raid

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRAID5_ParityIsRotatingXOR(t *testing.T) {
	r, err := NewRAID5Controller(3, 2)
	assert.NoError(t, err)

	data := []byte{
		0x01, 0x02, 0x10, 0x20, // stripe 0: parity on disk 0
		0xFF, 0x00, 0x0F, 0xF0, // stripe 1: parity on disk 1
		0xAA, 0x55, 0xAA, 0x55, // stripe 2: parity on disk 2
	}
	assert.NoError(t, r.Write(data, 0))

	assert.Equal(t, [][]byte{{0x11, 0x22}, {0xFF, 0x00}, {0xAA, 0x55}}, r.disks[0].Data)
	assert.Equal(t, [][]byte{{0x01, 0x02}, {0xF0, 0xF0}, {0xAA, 0x55}}, r.disks[1].Data)
	assert.Equal(t, [][]byte{{0x10, 0x20}, {0x0F, 0xF0}, {0x00, 0x00}}, r.disks[2].Data)

	// A one-byte overwrite must update the parity as well.
	assert.NoError(t, r.Write([]byte{0x03}, 0))
	assert.Equal(t, []byte{0x13, 0x22}, r.disks[0].Data[0])
}
