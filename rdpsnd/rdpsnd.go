// Package rdpsnd reads and writes the messages of the audio output virtual channel (MS-RDPEA).
package rdpsnd

import (
	"encoding/binary"
	"errors"
)

// Message types of the SNDPROLOG header.
const (
	Close       = 0x01
	Wave        = 0x02
	SetVolume   = 0x03
	SetPitch    = 0x04
	WaveConfirm = 0x05
	Training    = 0x06
	Formats     = 0x07
	CryptKey    = 0x08
	QualityMode = 0x0C
	Wave2       = 0x0D
)

// FormatPCM is the wFormatTag of uncompressed PCM.
const FormatPCM = 0x0001

const (
	capsAlive   = 0x00000001
	highQuality = 0x0002
	version     = 8
)

// ErrShort is returned for a message shorter than its fields.
var ErrShort = errors.New("rdpsnd: short message")

// Format is one AUDIO_FORMAT.
type Format struct {
	Tag           uint16
	Channels      uint16
	SamplesPerSec uint32
	BytesPerSec   uint32
	BlockAlign    uint16
	BitsPerSample uint16
	Extra         []byte
}

// Message is a header and its body.
type Message struct {
	Type byte
	Size uint16
	Body []byte
}

// ServerFormats is the Server Audio Formats and Version PDU.
type ServerFormats struct {
	Version uint16
	Formats []Format
}

// WaveInfo is the Wave Info PDU, or a Wave2 PDU with its data.
type WaveInfo struct {
	TimeStamp uint16
	FormatNo  uint16
	BlockNo   byte
	Data      []byte
}

// Parse splits a channel payload into its header and body.
func Parse(data []byte) (*Message, error) {
	if len(data) < 4 {
		return nil, ErrShort
	}

	return &Message{Type: data[0], Size: binary.LittleEndian.Uint16(data[2:]), Body: data[4:]}, nil
}

// ParseServerFormats reads the body of a Server Audio Formats and Version PDU.
func ParseServerFormats(body []byte) (*ServerFormats, error) {
	if len(body) < 20 {
		return nil, ErrShort
	}

	count := int(binary.LittleEndian.Uint16(body[14:]))
	out := &ServerFormats{Version: binary.LittleEndian.Uint16(body[17:])}
	rest := body[20:]

	for range count {
		if len(rest) < 18 {
			return nil, ErrShort
		}

		f := Format{
			Tag:           binary.LittleEndian.Uint16(rest),
			Channels:      binary.LittleEndian.Uint16(rest[2:]),
			SamplesPerSec: binary.LittleEndian.Uint32(rest[4:]),
			BytesPerSec:   binary.LittleEndian.Uint32(rest[8:]),
			BlockAlign:    binary.LittleEndian.Uint16(rest[12:]),
			BitsPerSample: binary.LittleEndian.Uint16(rest[14:]),
		}

		extra := int(binary.LittleEndian.Uint16(rest[16:]))
		if len(rest) < 18+extra {
			return nil, ErrShort
		}

		f.Extra = append([]byte(nil), rest[18:18+extra]...)
		out.Formats = append(out.Formats, f)
		rest = rest[18+extra:]
	}

	return out, nil
}

func header(kind byte, body []byte) []byte {
	out := []byte{kind, 0, 0, 0}
	binary.LittleEndian.PutUint16(out[2:], uint16(len(body)))

	return append(out, body...)
}

// ClientFormats builds the Client Audio Formats and Version PDU.
func ClientFormats(formats []Format) []byte {
	body := binary.LittleEndian.AppendUint32(nil, capsAlive)
	body = binary.LittleEndian.AppendUint32(body, 0xFFFFFFFF)
	body = binary.LittleEndian.AppendUint32(body, 0)
	body = append(body, 0, 0)
	body = binary.LittleEndian.AppendUint16(body, uint16(len(formats)))
	body = append(body, 0)
	body = binary.LittleEndian.AppendUint16(body, version)
	body = append(body, 0)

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

// QualityModePDU builds the Quality Mode PDU asking for high quality.
func QualityModePDU() []byte {
	return header(QualityMode, []byte{highQuality, 0, 0, 0})
}

// TrainingConfirm answers a Training PDU body with the same time stamp and size.
func TrainingConfirm(body []byte) ([]byte, error) {
	if len(body) < 4 {
		return nil, ErrShort
	}

	return header(Training, body[:4]), nil
}

// ParseWaveInfo reads a Wave Info PDU body; Data holds its first four bytes of audio.
func ParseWaveInfo(body []byte) (*WaveInfo, error) {
	if len(body) < 12 {
		return nil, ErrShort
	}

	return &WaveInfo{
		TimeStamp: binary.LittleEndian.Uint16(body),
		FormatNo:  binary.LittleEndian.Uint16(body[2:]),
		BlockNo:   body[4],
		Data:      append([]byte(nil), body[8:12]...),
	}, nil
}

// Complete returns the audio of the Wave PDU that follows a Wave Info PDU.
func (w *WaveInfo) Complete(wave []byte) ([]byte, error) {
	if len(wave) < 4 {
		return nil, ErrShort
	}

	out := append([]byte(nil), wave...)
	copy(out, w.Data)

	return out, nil
}

// ParseWave2 reads a Wave2 PDU body with its audio.
func ParseWave2(body []byte) (*WaveInfo, error) {
	if len(body) < 12 {
		return nil, ErrShort
	}

	return &WaveInfo{
		TimeStamp: binary.LittleEndian.Uint16(body),
		FormatNo:  binary.LittleEndian.Uint16(body[2:]),
		BlockNo:   body[4],
		Data:      body[12:],
	}, nil
}

// WaveConfirmPDU confirms a played block.
func WaveConfirmPDU(timeStamp uint16, block byte) []byte {
	body := binary.LittleEndian.AppendUint16(nil, timeStamp)

	return header(WaveConfirm, append(body, block, 0))
}
