package books

import (
	"bytes"
	"testing"
)

// koFixture is a file whose bytes differ at every sampled offset.
func koFixture(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i*7 + i/1024)
	}
	return b
}

// The digests were worked out separately from KOReader's util.partialMD5,
// with the offsets written out as LuaJIT computes them (0, 1024, 4096, …).
func TestPartialMD5(t *testing.T) {
	for _, c := range []struct {
		size int
		want string
	}{
		{0, "d41d8cd98f00b204e9800998ecf8427e"},
		{100, "109febc79b8e9e79d686d0773cf44fa0"},
		{1024, "6d253fc98a6e6aef5f34e4153a8f567d"},
		{1500, "da68df001b08414d314454827b6cdfb5"},
		{5000, "84b90ecaf1984c8f5d75c939ed08d2be"},
		{300000, "75827ee9a03d2ec3764291807745ca7f"},
		{2000000, "b861e18eedb959dfeffb075cafaa1683"},
	} {
		got, err := PartialMD5(bytes.NewReader(koFixture(c.size)))
		if err != nil || got != c.want {
			t.Errorf("%d bytes: %s %v, want %s", c.size, got, err, c.want)
		}
	}
}
