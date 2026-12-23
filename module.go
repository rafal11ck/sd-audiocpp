package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"maps"
	"strconv"
	"strings"
	"sync"
)

type module struct {
	cfg    *config
	cfgErr error
	server *server
	in     *bufio.Reader

	mu       sync.Mutex
	out      *bufio.Writer
	settings map[string]string
	busy     bool
	paused   bool
	cancel   context.CancelFunc
	finished chan struct{}
}

func newModule(cfg *config, cfgErr error, srv *server, in io.Reader, out io.Writer) *module {
	return &module{
		cfg:      cfg,
		cfgErr:   cfgErr,
		server:   srv,
		in:       bufio.NewReader(in),
		out:      bufio.NewWriter(out),
		settings: map[string]string{},
	}
}

func (m *module) run() error {
	defer m.quit()
	for {
		line, err := m.in.ReadString('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		command := strings.TrimSuffix(line, "\n")
		switch {
		case command == "INIT":
			if m.cfgErr != nil {
				m.reply("399-"+m.cfgErr.Error(), "399 ERR CANT INIT MODULE")
				return m.cfgErr
			}
			m.reply(fmt.Sprintf("299-%d voices", len(m.cfg.voices)), "299 OK LOADED SUCCESSFULLY")
		case command == "AUDIO":
			m.reply("207 OK RECEIVING AUDIO SETTINGS")
			params, err := m.readParams()
			if err != nil {
				return err
			}
			if params["audio_output_method"] == "server" {
				m.reply("203 OK AUDIO INITIALIZED")
			} else {
				m.reply("300-only server audio is supported", "300 MODULE ERROR")
			}
		case command == "LOGLEVEL":
			m.reply("207 OK RECEIVING LOGLEVEL SETTINGS")
			if _, err := m.readParams(); err != nil {
				return err
			}
			m.reply("203 OK LOGLEVEL SET")
		case strings.HasPrefix(command, "DEBUG"):
			m.reply("200 OK DEBUGGING " + strings.Fields(command + " OFF")[1])
		case command == "SET":
			m.reply("203 OK RECEIVING SETTINGS")
			params, err := m.readParams()
			if err != nil {
				return err
			}
			m.mu.Lock()
			maps.Copy(m.settings, params)
			m.mu.Unlock()
			m.reply("203 OK SETTINGS RECEIVED")
		case strings.HasPrefix(command, "LIST VOICES"):
			m.listVoices(strings.Fields(command)[2:])
		case command == "SPEAK", command == "CHAR", command == "KEY", command == "SOUND_ICON":
			if err := m.speak(command); err != nil {
				return err
			}
		case command == "STOP":
			m.stop(false)
		case command == "PAUSE":
			m.stop(true)
		case command == "QUIT":
			m.quit()
			m.reply("210 OK QUIT")
			return nil
		default:
			m.reply("300 ERR UNKNOWN COMMAND")
		}
	}
}

func (m *module) readBlock() ([]string, error) {
	var lines []string
	for {
		line, err := m.in.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSuffix(line, "\n")
		if line == "." {
			return lines, nil
		}
		lines = append(lines, line)
	}
}

func (m *module) readParams() (map[string]string, error) {
	lines, err := m.readBlock()
	if err != nil {
		return nil, err
	}
	params := map[string]string{}
	for _, line := range lines {
		key, value, _ := strings.Cut(line, "=")
		if value == "NULL" {
			value = ""
		}
		params[key] = value
	}
	return params, nil
}

func (m *module) listVoices(filter []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	listed := false
	for _, v := range m.cfg.voices {
		if len(filter) > 0 && !strings.EqualFold(filter[0], v.language) &&
			!strings.EqualFold(filter[0], primaryLanguage(v.language)) {
			continue
		}
		if len(filter) > 1 && !strings.EqualFold(filter[1], "none") {
			continue
		}
		fmt.Fprintf(m.out, "200-%s\t%s\tnone\n", v.name, v.language)
		listed = true
	}
	if listed {
		m.writeLocked("200 OK VOICE LIST SENT")
	} else {
		m.writeLocked("304 CANT LIST VOICES")
	}
}

func (m *module) speak(kind string) error {
	m.reply("202 OK RECEIVING MESSAGE")
	lines, err := m.readBlock()
	if err != nil {
		return err
	}
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(line, ".")
	}
	text := strings.Join(lines, "\n")
	if kind != "SPEAK" && len(lines) > 1 {
		m.reply("305 DATA MORE THAN ONE LINE")
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if text == "" || m.busy {
		m.writeLocked("301 ERROR CANT SPEAK")
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.busy, m.paused, m.cancel = true, false, cancel
	m.finished = make(chan struct{})
	settings := maps.Clone(m.settings)
	m.writeLocked("200 OK SPEAKING")
	go m.say(ctx, kind, text, settings, m.finished)
	return nil
}

func (m *module) say(ctx context.Context, kind, text string, settings map[string]string, finished chan struct{}) {
	defer close(finished)
	m.reply("701 BEGIN")
	err := m.render(ctx, kind, text, settings)
	if err != nil && ctx.Err() == nil {
		log.Print(err)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	stopped := ctx.Err() != nil
	m.cancel()
	m.busy = false
	switch {
	case stopped && m.paused:
		m.writeLocked("704 PAUSE")
	case stopped || err != nil:
		m.writeLocked("703 STOP")
	default:
		m.writeLocked("702 END")
	}
}

func (m *module) render(ctx context.Context, kind, text string, settings map[string]string) error {
	switch kind {
	case "SOUND_ICON":
		m.reply("706-"+text, "706 ICON")
		return nil
	case "KEY":
		text = strings.ReplaceAll(text, "_", " ")
	case "SPEAK":
		text = plainText(text)
	}
	if strings.TrimSpace(text) == "" {
		return nil
	}
	v := m.cfg.pick(text, settings, kind == "SPEAK")
	return m.server.speak(ctx, m.cfg.engines[v.name], text, func(pcm []byte, format wavFormat) error {
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return m.writeAudio(pcm, format)
	})
}

func (m *module) stop(pause bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy {
		m.paused = pause
		m.cancel()
	}
}

func (m *module) quit() {
	m.stop(false)
	m.mu.Lock()
	finished := m.finished
	m.mu.Unlock()
	if finished != nil {
		<-finished
	}
}

func (m *module) reply(lines ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writeLocked(lines...)
}

func (m *module) writeLocked(lines ...string) {
	for _, line := range lines {
		m.out.WriteString(line)
		m.out.WriteByte('\n')
	}
	m.out.Flush()
}

func (m *module) writeAudio(pcm []byte, format wavFormat) error {
	samples := len(pcm) / (format.channels * format.bits / 8)
	var b bytes.Buffer
	b.WriteString("705-bits=" + strconv.Itoa(format.bits) + "\n")
	b.WriteString("705-num_channels=" + strconv.Itoa(format.channels) + "\n")
	b.WriteString("705-sample_rate=" + strconv.Itoa(format.sampleRate) + "\n")
	b.WriteString("705-num_samples=" + strconv.Itoa(samples) + "\n")
	b.WriteString("705-big_endian=0\n")
	b.WriteString("705-AUDIO\x00")
	for _, c := range pcm[:samples*format.channels*format.bits/8] {
		if c == '\n' || c == 0x7d {
			b.WriteByte(0x7d)
			c ^= 0x20
		}
		b.WriteByte(c)
	}
	b.WriteString("\n705 AUDIO\n")
	if _, err := m.out.Write(b.Bytes()); err != nil {
		return err
	}
	return m.out.Flush()
}
