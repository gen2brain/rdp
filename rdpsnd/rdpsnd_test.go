package rdpsnd

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func serverFormats(version uint16, formats ...Format) []byte {
	body := make([]byte, 20)
	binary.LittleEndian.PutUint16(body[14:], uint16(len(formats)))
	binary.LittleEndian.PutUint16(body[17:], version)

	for _, f := range formats {
		body = binary.LittleEndian.AppendUint16(body, f.Tag)
		body = binary.LittleEndian.AppendUint16(body, f.Channels)
		body = binary.LittleEndian.AppendUint32(body, f.SamplesPerSec)
		body = binary.LittleEndian.AppendUint32(body, f.BytesPerSec)
		body = binary.LittleEndian.AppendUint16(body, f.BlockAlign)
		body = binary.LittleEndian.AppendUint16(body, f.BitsPerSample)
		body = binary.LittleEndian.AppendUint16(body, uint16(len(f.Extra)))
		body = append(body, f.Extra...)
	}

	return header(Formats, body)
}

func TestFormats(t *testing.T) {
	pcm := Format{Tag: FormatPCM, Channels: 2, SamplesPerSec: 44100, BytesPerSec: 176400, BlockAlign: 4, BitsPerSample: 16}
	aac := Format{Tag: 0xA106, Channels: 2, SamplesPerSec: 48000, BytesPerSec: 24000, BlockAlign: 4, BitsPerSample: 16, Extra: []byte{1, 2, 3}}

	msg, err := Parse(serverFormats(8, aac, pcm))
	if err != nil || msg.Type != Formats || int(msg.Size) != len(msg.Body) {
		t.Fatalf("header %+v %v", msg, err)
	}

	server, err := ParseServerFormats(msg.Body)
	if err != nil || server.Version != 8 || len(server.Formats) != 2 {
		t.Fatalf("server formats %+v %v", server, err)
	}

	if got := server.Formats[0]; got.Tag != 0xA106 || !bytes.Equal(got.Extra, []byte{1, 2, 3}) || server.Formats[1].SamplesPerSec != 44100 {
		t.Errorf("formats %+v", server.Formats)
	}

	reply, err := Parse(ClientFormats([]Format{pcm}))
	if err != nil || reply.Type != Formats {
		t.Fatal(err)
	}

	if flags := binary.LittleEndian.Uint32(reply.Body); flags != capsAlive {
		t.Errorf("flags %x", flags)
	}

	back, err := ParseServerFormats(reply.Body)
	if err != nil || back.Version != version || len(back.Formats) != 1 || back.Formats[0].BitsPerSample != 16 || back.Formats[0].BlockAlign != 4 {
		t.Errorf("client formats read back %+v %v", back, err)
	}

	broken := serverFormats(8, aac)
	if _, err := ParseServerFormats(broken[4 : len(broken)-1]); !errors.Is(err, ErrShort) {
		t.Errorf("cut extra data: %v", err)
	}

	if _, err := ParseServerFormats(make([]byte, 19)); !errors.Is(err, ErrShort) {
		t.Errorf("cut header: %v", err)
	}
}

func TestWaves(t *testing.T) {
	info := []byte{0x34, 0x12, 1, 0, 7, 0, 0, 0, 'a', 'b', 'c', 'd'}

	wave, err := ParseWaveInfo(info)
	if err != nil || wave.TimeStamp != 0x1234 || wave.FormatNo != 1 || wave.BlockNo != 7 {
		t.Fatalf("wave info %+v %v", wave, err)
	}

	audio, err := wave.Complete([]byte{0, 0, 0, 0, 'e', 'f'})
	if err != nil || string(audio) != "abcdef" {
		t.Errorf("wave %q %v", audio, err)
	}

	if _, err := wave.Complete([]byte{1, 2}); !errors.Is(err, ErrShort) {
		t.Errorf("short wave: %v", err)
	}

	two, err := ParseWave2(append([]byte{1, 0, 0, 0, 9, 0, 0, 0, 0xAA, 0xBB, 0xCC, 0xDD}, 'x', 'y'))
	if err != nil || two.TimeStamp != 1 || two.BlockNo != 9 || string(two.Data) != "xy" {
		t.Errorf("wave2 %+v %v", two, err)
	}

	if got := WaveConfirmPDU(0x1234, 7); !bytes.Equal(got, []byte{WaveConfirm, 0, 4, 0, 0x34, 0x12, 7, 0}) {
		t.Errorf("confirm % x", got)
	}

	confirm, err := TrainingConfirm([]byte{0x10, 0x20, 0x00, 0x04, 9, 9})
	if err != nil || !bytes.Equal(confirm, []byte{Training, 0, 4, 0, 0x10, 0x20, 0x00, 0x04}) {
		t.Errorf("training confirm % x %v", confirm, err)
	}

	if got := QualityModePDU(); !bytes.Equal(got, []byte{QualityMode, 0, 4, 0, 2, 0, 0, 0}) {
		t.Errorf("quality % x", got)
	}

	for _, short := range [][]byte{nil, {1, 2, 3}} {
		if _, err := Parse(short); !errors.Is(err, ErrShort) {
			t.Errorf("parse %v: %v", short, err)
		}
	}
}
