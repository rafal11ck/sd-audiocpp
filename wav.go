package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/image/riff"
)

type wavFormat struct {
	channels   int
	sampleRate int
	bits       int
}

var errBadWAV = errors.New("audio chunk is not 16-bit PCM WAV")

func parseWAV(data []byte) ([]byte, wavFormat, error) {
	var format wavFormat
	formType, chunks, err := riff.NewReader(bytes.NewReader(data))
	if err != nil || formType != (riff.FourCC{'W', 'A', 'V', 'E'}) {
		return nil, format, errBadWAV
	}
	for {
		id, _, chunk, err := chunks.Next()
		if err != nil {
			return nil, format, errBadWAV
		}
		switch id {
		case riff.FourCC{'f', 'm', 't', ' '}:
			var header struct {
				AudioFormat, Channels uint16
				SampleRate, ByteRate  uint32
				BlockAlign, Bits      uint16
			}
			if binary.Read(chunk, binary.LittleEndian, &header) != nil || header.AudioFormat != 1 {
				return nil, format, errBadWAV
			}
			format = wavFormat{int(header.Channels), int(header.SampleRate), int(header.Bits)}
		case riff.FourCC{'d', 'a', 't', 'a'}:
			if format.bits != 16 || format.channels < 1 || format.sampleRate < 1 {
				return nil, format, errBadWAV
			}
			pcm, err := io.ReadAll(chunk)
			if err != nil {
				return nil, format, errBadWAV
			}
			return pcm, format, nil
		}
	}
}
