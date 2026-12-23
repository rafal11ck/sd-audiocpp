package main

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const testConfig = `
AddVoice "en" "MALE1" "Ryan"
AddVoice "en" "FEMALE1" "Serena"
AddVoice "pl" "MALE1" "Polski"
DefaultVoice "Ryan"
AudiocppVoice "Ryan" "qwen" "voice_id=Ryan"
AudiocppVoice "Serena" "qwen" "voice_id=Serena"
AudiocppVoice "Polski" "voxcpm2" "retry_badcase=false"
AudiocppVoicePrefix "Polski" "(A calm voice)"
`

func wav(rate, samples int, fill byte) []byte {
	var b bytes.Buffer
	data := bytes.Repeat([]byte{fill}, samples*2)
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, field := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		binary.Write(&b, binary.LittleEndian, field)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes()
}

type fakeServer struct {
	mu           sync.Mutex
	installed    map[string]bool
	installPolls int
	requests     []map[string]any
	disconnected chan struct{}
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body map[string]any
	if r.Method == http.MethodPost {
		json.NewDecoder(r.Body).Decode(&body)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/v1/models/load":
		if !f.installed[body["package_id"].(string)] {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"message":"not installed","type":"not_found"}}`)
			return
		}
		fmt.Fprint(w, `{"loaded":true}`)
	case "/v1/ui/models/install":
		fmt.Fprint(w, `{"state":"queued"}`)
	case "/v1/ui/models/install-status":
		f.installPolls++
		if f.installPolls < 2 {
			fmt.Fprint(w, `{"state":"running","progress_percent":50}`)
			return
		}
		f.installed[r.URL.Query().Get("id")] = true
		fmt.Fprint(w, `{"state":"complete"}`)
	case "/v1/tasks/stream":
		f.requests = append(f.requests, body)
		text := body["request"].(map[string]any)["text"].(string)
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := base64.StdEncoding.EncodeToString(wav(24000, 4, '\n'))
		fmt.Fprintf(w, "data: {\"type\":\"task.stream.event\",\"event\":{\"audio\":%q,\"is_final\":false}}\n\n", chunk)
		w.(http.Flusher).Flush()
		if strings.Contains(text, "long") {
			f.mu.Unlock()
			<-r.Context().Done()
			close(f.disconnected)
			f.mu.Lock()
			return
		}
		named := base64.StdEncoding.EncodeToString(wav(48000, 2, 0x7d))
		fmt.Fprintf(w, "data: {\"type\":\"task.stream.event\",\"event\":{\"named_audio_outputs\":[{\"id\":\"chunk_0\",\"audio\":%q,\"format\":\"wav\"}],\"is_final\":false}}\n\n", named)
		fmt.Fprint(w, "data: {\"type\":\"task.stream.done\",\"result\":{}}\n\ndata: [DONE]\n\n")
	default:
		http.NotFound(w, r)
	}
}

type session struct {
	t     *testing.T
	in    *io.PipeWriter
	lines chan string
}

func startSession(t *testing.T, f *fakeServer) *session {
	cfg, err := parseConfig(strings.NewReader(testConfig))
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	m := newModule(cfg, nil, &server{url: ts.URL, client: ts.Client()}, inR, outW)
	go func() { m.run(); outW.Close() }()
	s := &session{t: t, in: inW, lines: make(chan string, 100)}
	go func() {
		scanner := bufio.NewScanner(outR)
		for scanner.Scan() {
			s.lines <- scanner.Text()
		}
		close(s.lines)
	}()
	return s
}

func (s *session) send(lines ...string) {
	for _, line := range lines {
		io.WriteString(s.in, line+"\n")
	}
}

func (s *session) expect(want string) string {
	s.t.Helper()
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				s.t.Fatalf("output closed, want %q", want)
			}
			if strings.HasPrefix(line, want) {
				return line
			}
		case <-time.After(5 * time.Second):
			s.t.Fatalf("timeout waiting for %q", want)
		}
	}
}

func TestSpeakDetectsLanguageInstallsAndStreams(t *testing.T) {
	f := &fakeServer{installed: map[string]bool{"qwen": true}, disconnected: make(chan struct{})}
	s := startSession(t, f)
	s.send("INIT")
	s.expect("299 OK")
	s.send("AUDIO", "audio_output_method=server", ".")
	s.expect("203 OK AUDIO INITIALIZED")
	s.send("SET", "language=en", "synthesis_voice=NULL", "voice=male1", ".")
	s.expect("203 OK SETTINGS RECEIVED")
	s.send("LIST VOICES")
	s.expect("200-Ryan\ten\tnone")
	s.expect("200-Polski\tpl\tnone")
	s.expect("200 OK VOICE LIST SENT")

	s.send("SPEAK", "<speak>Dzień dobry, jak się dzisiaj masz?</speak>", ".")
	s.expect("202 OK")
	s.expect("200 OK SPEAKING")
	s.expect("701 BEGIN")
	if got := s.expect("705-sample_rate="); got != "705-sample_rate=24000" {
		t.Errorf("first chunk %s", got)
	}
	if got := s.expect("705-num_samples="); got != "705-num_samples=4" {
		t.Errorf("first chunk %s", got)
	}
	if got := s.expect("705-AUDIO"); got != "705-AUDIO\x00"+strings.Repeat("\x7d\x2a", 8) {
		t.Errorf("escaped data %q", got)
	}
	if got := s.expect("705-sample_rate="); got != "705-sample_rate=48000" {
		t.Errorf("named chunk %s", got)
	}
	if got := s.expect("705-AUDIO"); got != "705-AUDIO\x00"+strings.Repeat("\x7d\x5d", 4) {
		t.Errorf("escaped data %q", got)
	}
	s.expect("702 END")

	s.send("SPEAK", "Hello there, how are you today?", "..and the dot stays.", ".")
	s.expect("200 OK SPEAKING")
	s.expect("702 END")

	f.mu.Lock()
	pl, en := f.requests[0], f.requests[1]
	f.mu.Unlock()
	if pl["model"] != "voxcpm2" || pl["request"].(map[string]any)["text"] != "(A calm voice)Dzień dobry, jak się dzisiaj masz?" {
		t.Errorf("Polish request %v", pl)
	}
	if en["request"].(map[string]any)["text"] != "Hello there, how are you today?\n.and the dot stays." {
		t.Errorf("dot-stuffed line %q", en["request"].(map[string]any)["text"])
	}
	if en["model"] != "qwen" || en["request"].(map[string]any)["options"].(map[string]any)["voice_id"] != "Ryan" {
		t.Errorf("English request %v", en)
	}

	s.send("QUIT")
	s.expect("210 OK QUIT")
}

func TestStopDisconnectsStream(t *testing.T) {
	f := &fakeServer{installed: map[string]bool{"qwen": true}, disconnected: make(chan struct{})}
	s := startSession(t, f)
	s.send("INIT", "SET", "synthesis_voice=Serena", ".")
	s.expect("203 OK SETTINGS RECEIVED")
	s.send("SPEAK", "A long English sentence that keeps going.", ".")
	s.expect("701 BEGIN")
	s.expect("705 AUDIO")
	s.send("STOP")
	s.expect("703 STOP")
	select {
	case <-f.disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("server never saw the client leave")
	}
	f.mu.Lock()
	options := f.requests[0]["request"].(map[string]any)["options"].(map[string]any)
	f.mu.Unlock()
	if options["voice_id"] != "Serena" {
		t.Errorf("chosen voice %v", options)
	}
}

func TestConfigErrors(t *testing.T) {
	for _, conf := range []string{
		`AddVoice "en" "MALE1" "Ryan"`,
		`AudiocppVoice "Ryan" "qwen" "voice_id"`,
		`Bogus "x"`,
		`AddVoice "en "MALE1" "Ryan`,
	} {
		if _, err := parseConfig(strings.NewReader(conf)); err == nil {
			t.Errorf("accepted %q", conf)
		}
	}
}

func TestPlainText(t *testing.T) {
	got := plainText(`<speak>Fish &amp; chips<mark name="x"/> &lt;3<break time="1s"/>now</speak>`)
	if got != "Fish & chips <3 now" {
		t.Errorf("got %q", got)
	}
}
