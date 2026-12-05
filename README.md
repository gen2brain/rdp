## rdp
[![Status](https://github.com/gen2brain/rdp/actions/workflows/test.yml/badge.svg)](https://github.com/gen2brain/rdp/actions)
[![Go Reference](https://pkg.go.dev/badge/github.com/gen2brain/rdp.svg)](https://pkg.go.dev/github.com/gen2brain/rdp)

`rdp` is an RDP client library in pure Go, a fork of [casvisor/gordp](https://github.com/casvisor/gordp). No CGo.

### Usage

```go
comp := rdp.NewCompositor()
comp.OnFrame = func(dirty image.Rectangle) {
	pix, width, height := comp.Picture()
	paint(pix, width, height, dirty) // 4 bytes per pixel: R, G, B, A
}

c := rdp.NewClient("10.0.0.5:3389", "", "user", "secret", rdp.WithGFX(comp, rdp.GFXOptions{}))
if err := c.Connect(); err != nil {
	return err
}
defer c.Close()

for {
	if _, err := c.PumpFrame(100 * time.Millisecond); err != nil {
		return err
	}
}
```

Input goes back with `KeyScancode`, `KeyUnicode`, `MouseMove`, `MouseButton` and `MouseWheel`; these are the
only methods safe to call while another goroutine pumps. `SetClipboard` and `Resize` belong on the pumping
goroutine.

### Changes from gordp

- H.264 in the graphics pipeline, AVC420 and AVC444, through a decoder the caller provides
  (`GFXOptions.H264`), and a compositor that draws the surfaces into one picture.
- Audio output (MS-RDPEA), PCM through `OnAudio`.
- `WithServerCertCheck` and `WithPasswordPrompt`, so an application can ask about an unknown certificate and
  for a missing password during the handshake.
- `OnLogon` and `NLA`, to tell whether the server accepted the password.
- `ErrDisconnected` for a session the server ended.
- Lock key sync and the Pause key; a fix for the fast-path sync event.
- The computer name is sent as the client name (`WithClientName` overrides it).
- Limits on what a server can make the client allocate: graphics surfaces and caches, virtual channel
  messages.

### Supported

- Security: TLS with NLA (CredSSP, NTLMv2), and Standard RDP Security when enabled.
- Graphics: bitmap updates (RLE, planar) and the graphics pipeline with ClearCodec, planar, RemoteFX
  Progressive and H.264.
- Channels: clipboard (text, images, files), display resize, drive redirection, audio output.
- Tested with Windows 11 and xrdp.

### License

Apache-2.0, as gordp.
