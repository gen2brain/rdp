package pdu

import (
	"bytes"
	"testing"
)

func TestKeyboardEvents(t *testing.T) {
	for name, c := range map[string]struct{ got, want []byte }{
		"a down":         {ScancodeEvent(0x1E, true, false), []byte{0x00, 0x1E}},
		"right ctrl up":  {ScancodeEvent(0x1D, false, true), []byte{0x03, 0x1D}},
		"pause ctrl":     {ScancodeEventE1(0x1D, true), []byte{0x04, 0x1D}},
		"pause ctrl up":  {ScancodeEventE1(0x1D, false), []byte{0x05, 0x1D}},
		"sync none":      {SyncEvent(0), []byte{0x60}},
		"sync caps+num":  {SyncEvent(0x06), []byte{0x66}},
		"sync all, kana": {SyncEvent(0x0F), []byte{0x6F}},
	} {
		if !bytes.Equal(c.got, c.want) {
			t.Errorf("%s: % x, want % x", name, c.got, c.want)
		}
	}
}
