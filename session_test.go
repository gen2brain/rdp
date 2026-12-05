package rdp

import (
	"encoding/binary"
	"testing"
)

func TestSaveSession(t *testing.T) {
	info := func(infoType uint32, extra ...byte) []byte {
		return append(binary.LittleEndian.AppendUint32(nil, infoType), extra...)
	}
	extended := func(fields uint32) []byte {
		return info(infoTypeLogonExtended, append([]byte{0, 0}, binary.LittleEndian.AppendUint32(nil, fields)...)...)
	}

	tests := []struct {
		name   string
		bodies [][]byte
		calls  int
	}{
		{"logon", [][]byte{info(infoTypeLogon)}, 1},
		{"long", [][]byte{info(infoTypeLogonLong)}, 1},
		{"plain notify twice", [][]byte{info(infoTypePlainNotify), info(infoTypePlainNotify)}, 1},
		{"auto-reconnect cookie", [][]byte{extended(logonExAutoReconnect)}, 1},
		{"logon errors only", [][]byte{extended(0x2)}, 0},
		{"short extended", [][]byte{info(infoTypeLogonExtended)}, 0},
		{"unknown type", [][]byte{info(7)}, 0},
		{"short", [][]byte{{0, 0}}, 0},
	}
	for _, tt := range tests {
		calls := 0
		c := &Client{OnLogon: func() { calls++ }}
		for _, b := range tt.bodies {
			c.saveSession(b)
		}
		if calls != tt.calls {
			t.Errorf("%s: OnLogon called %d times, want %d", tt.name, calls, tt.calls)
		}
	}
}
