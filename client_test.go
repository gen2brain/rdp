package rdp

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestClientName(t *testing.T) {
	for host, want := range map[string]string{
		"build-box":                       "build-box",
		"build-box.lan.example.com":       "build-box",
		"a-very-long-workstation-name":    "a-very-long-wor",
		"čćžšđ-računar-u-kancelariji.lan": "čćžšđ-računar-u",
		"":                                "rdp",
		" ":                               "rdp",
	} {
		if got := clientName(host); got != want {
			t.Errorf("%q: %q, want %q", host, got, want)
		}
	}

	if c := NewClient("h:3389", "", "u", "p", WithClientName("other.example")); c.name != "other" {
		t.Errorf("WithClientName: %q", c.name)
	}

	if c := NewClient("h:3389", "", "u", "p"); c.name == "" || strings.Contains(c.name, ".") {
		t.Errorf("default name %q", c.name)
	}
}

func TestChannelReassembly(t *testing.T) {
	chunk := func(total, flags uint32, body string) []byte {
		b := binary.LittleEndian.AppendUint32(nil, total)
		return append(binary.LittleEndian.AppendUint32(b, flags), body...)
	}

	c := &Client{vc: &vcState{byID: map[uint16]*vchannel{7: {name: "test"}}}}
	vc := c.vc.byID[7]

	c.handleChannelData(7, chunk(10, channelFlagFirst, "abcdef"))
	if string(vc.buf) != "abcdef" || vc.drop {
		t.Errorf("first chunk: %q %v", vc.buf, vc.drop)
	}
	c.handleChannelData(7, chunk(10, channelFlagLast, "ghij"))
	if vc.buf != nil || vc.drop {
		t.Errorf("after the last chunk: %q %v", vc.buf, vc.drop)
	}

	c.handleChannelData(7, chunk(0xFFFFFFFF, channelFlagFirst, "abc"))
	if vc.buf != nil || !vc.drop || cap(vc.buf) != 0 {
		t.Errorf("a 4 GiB message was taken: %d bytes kept, drop %v", cap(vc.buf), vc.drop)
	}
	c.handleChannelData(7, chunk(0xFFFFFFFF, channelFlagLast, "def"))
	if vc.drop {
		t.Error("the last chunk did not end the dropped message")
	}

	c.handleChannelData(7, chunk(4, channelFlagFirst, "abc"))
	c.handleChannelData(7, chunk(4, 0, "defgh"))
	if vc.buf != nil || !vc.drop {
		t.Errorf("more data than announced was kept: %q", vc.buf)
	}
	c.handleChannelData(7, chunk(4, channelFlagLast, ""))

	c.handleChannelData(7, chunk(3, channelFlagFirst|channelFlagLast, "xyz"))
	if vc.buf != nil || vc.drop {
		t.Errorf("a single-chunk message: %q %v", vc.buf, vc.drop)
	}
}

func TestPasswordAskedOnce(t *testing.T) {
	asked := 0
	c := NewClient("h:3389", "", "u", "", WithPasswordPrompt(func() (string, error) {
		asked++
		return "", nil
	}))

	for range 2 {
		if err := c.askPassword(); err != nil {
			t.Fatal(err)
		}
	}

	if asked != 1 {
		t.Errorf("an empty password was asked %d times", asked)
	}
}
