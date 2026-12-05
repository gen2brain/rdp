package pdu

import (
	"encoding/binary"
	"testing"
)

func TestShareControlVersion(t *testing.T) {
	b := BuildConfirmActive(1007, 0x10000, 1024, 768)

	if got := binary.LittleEndian.Uint16(b[2:]); got != 0x0013 {
		t.Errorf("pduType %#04x, want a confirm active PDU (3) with TS_PROTOCOL_VERSION (0x10)", got)
	}

	sc, err := ReadShareControl(b)
	if err != nil || sc.PduType != 3 {
		t.Errorf("read back: %+v, %v", sc, err)
	}
}
