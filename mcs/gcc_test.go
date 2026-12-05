package mcs

import (
	"encoding/binary"
	"testing"
)

func TestClientCoreColorDepths(t *testing.T) {
	data := buildClientData(ClientConfig{DesktopWidth: 1024, DesktopHeight: 768})

	if got := binary.LittleEndian.Uint16(data[142:]); got != 0x000F {
		t.Errorf("supportedColorDepths %#04x, want 24, 16, 15 and 32 bpp (0x000F) and no other bits", got)
	}
}
