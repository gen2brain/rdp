package rdp

import (
	"github.com/gen2brain/rdp/rdpsnd"
)

// Audio is a block of PCM sound from the remote session, interleaved little-endian samples.
type Audio struct {
	Rate     int
	Channels int
	Bits     int
	Data     []byte
}

type sndState struct {
	formats []rdpsnd.Format
	pending *rdpsnd.WaveInfo
}

func playable(f rdpsnd.Format) bool {
	return f.Tag == rdpsnd.FormatPCM && (f.BitsPerSample == 8 || f.BitsPerSample == 16) &&
		f.Channels >= 1 && f.Channels <= 8 && f.SamplesPerSec >= 8000 && f.SamplesPerSec <= 192000
}

func (c *Client) handleRdpsnd(data []byte) {
	s := &c.vc.snd

	if s.pending != nil {
		wave := s.pending
		s.pending = nil

		if audio, err := wave.Complete(data); err == nil {
			c.playWave(wave, audio)
		}

		return
	}

	msg, err := rdpsnd.Parse(data)
	if err != nil {
		return
	}

	switch msg.Type {
	case rdpsnd.Formats:
		server, err := rdpsnd.ParseServerFormats(msg.Body)
		if err != nil {
			return
		}

		s.formats = nil

		if c.OnAudio != nil {
			for _, f := range server.Formats {
				if playable(f) {
					s.formats = append(s.formats, f)
				}
			}
		}

		_ = c.sendChannel(channelRdpsnd, rdpsnd.ClientFormats(s.formats))

		if server.Version >= 6 {
			_ = c.sendChannel(channelRdpsnd, rdpsnd.QualityModePDU())
		}
	case rdpsnd.Training:
		if reply, err := rdpsnd.TrainingConfirm(msg.Body); err == nil {
			_ = c.sendChannel(channelRdpsnd, reply)
		}
	case rdpsnd.Wave:
		if wave, err := rdpsnd.ParseWaveInfo(msg.Body); err == nil {
			s.pending = wave
		}
	case rdpsnd.Wave2:
		if wave, err := rdpsnd.ParseWave2(msg.Body); err == nil {
			c.playWave(wave, wave.Data)
		}
	}
}

func (c *Client) playWave(wave *rdpsnd.WaveInfo, audio []byte) {
	formats := c.vc.snd.formats

	if c.OnAudio != nil && int(wave.FormatNo) < len(formats) {
		f := formats[wave.FormatNo]
		c.OnAudio(Audio{Rate: int(f.SamplesPerSec), Channels: int(f.Channels), Bits: int(f.BitsPerSample), Data: audio})
	}

	_ = c.sendChannel(channelRdpsnd, rdpsnd.WaveConfirmPDU(wave.TimeStamp, wave.BlockNo))
}
