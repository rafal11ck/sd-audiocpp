package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/tmaxmax/go-sse"
)

const maxEventSize = 1 << 30

var (
	errNotInstalled = errors.New("package not installed")
	errNoConfig     = errors.New("usage: sd_audiocpp CONFIG")
)

type server struct {
	url    string
	client *http.Client
}

type audioSink func(pcm []byte, format wavFormat) error

func (s *server) speak(ctx context.Context, e *engine, text string, play audioSink) error {
	err := s.load(ctx, e.pkg)
	if errors.Is(err, errNotInstalled) {
		if err := s.install(ctx, e.pkg); err != nil {
			return err
		}
		err = s.load(ctx, e.pkg)
	}
	if err != nil {
		return err
	}
	return s.stream(ctx, e, text, play)
}

func (s *server) load(ctx context.Context, pkg string) error {
	resp, err := s.post(ctx, "/v1/models/load", map[string]string{
		"id": pkg, "package_id": pkg, "task": "tts", "mode": "streaming",
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("%s: %w", pkg, errNotInstalled)
	}
	return checkStatus(resp)
}

type installJob struct {
	State           string `json:"state"`
	Message         string `json:"message"`
	ProgressPercent int    `json:"progress_percent"`
}

func (s *server) install(ctx context.Context, pkg string) error {
	resp, err := s.post(ctx, "/v1/ui/models/install", map[string]string{"id": pkg})
	if err != nil {
		return err
	}
	err = checkStatus(resp)
	resp.Body.Close()
	if err != nil {
		return err
	}
	log.Printf("installing %s", pkg)
	progress := -2
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		job, err := s.installStatus(ctx, pkg)
		if err != nil {
			return err
		}
		switch job.State {
		case "complete":
			log.Printf("installed %s", pkg)
			return nil
		case "failed", "cancelled", "idle":
			return fmt.Errorf("installing %s: %s: %s", pkg, job.State, job.Message)
		}
		if job.ProgressPercent != progress {
			progress = job.ProgressPercent
			log.Printf("installing %s: %d%%", pkg, progress)
		}
	}
}

func (s *server) installStatus(ctx context.Context, pkg string) (installJob, error) {
	var job installJob
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		s.url+"/v1/ui/models/install-status?id="+url.QueryEscape(pkg), nil)
	if err != nil {
		return job, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return job, err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return job, err
	}
	return job, json.NewDecoder(resp.Body).Decode(&job)
}

type streamEvent struct {
	Type  string `json:"type"`
	Event struct {
		Audio             string `json:"audio"`
		NamedAudioOutputs []struct {
			Audio string `json:"audio"`
		} `json:"named_audio_outputs"`
	} `json:"event"`
	Error struct {
		Message string `json:"message"`
	} `json:"error"`
}

func (s *server) stream(ctx context.Context, e *engine, text string, play audioSink) error {
	request := map[string]any{"text": e.prefix + text}
	if len(e.options) > 0 {
		request["options"] = e.options
	}
	resp, err := s.post(ctx, "/v1/tasks/stream", map[string]any{
		"model": e.pkg, "stream_format": "sse", "request": request,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := checkStatus(resp); err != nil {
		return err
	}
	for ev, err := range sse.Read(resp.Body, &sse.ReadConfig{MaxEventSize: maxEventSize}) {
		if err != nil {
			return err
		}
		if ev.Data == "[DONE]" {
			return nil
		}
		var event streamEvent
		if err := json.Unmarshal([]byte(ev.Data), &event); err != nil {
			return fmt.Errorf("stream event: %w", err)
		}
		switch event.Type {
		case "task.stream.done":
			return nil
		case "error":
			return fmt.Errorf("%s: %s", e.pkg, event.Error.Message)
		}
		chunks := []string{event.Event.Audio}
		for _, output := range event.Event.NamedAudioOutputs {
			chunks = append(chunks, output.Audio)
		}
		for _, chunk := range chunks {
			if err := playChunk(chunk, play); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("%s: stream ended before task.stream.done", e.pkg)
}

func playChunk(chunk string, play audioSink) error {
	if chunk == "" {
		return nil
	}
	wav, err := base64.StdEncoding.DecodeString(chunk)
	if err != nil {
		return fmt.Errorf("audio chunk: %w", err)
	}
	pcm, format, err := parseWAV(wav)
	if err != nil {
		return err
	}
	return play(pcm, format)
}

func (s *server) post(ctx context.Context, path string, body any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.client.Do(req)
}

func checkStatus(resp *http.Response) error {
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	var body struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if json.Unmarshal(data, &body) == nil && body.Error.Message != "" {
		return fmt.Errorf("%s %s: %s", resp.Request.URL.Path, resp.Status, body.Error.Message)
	}
	return fmt.Errorf("%s %s: %s", resp.Request.URL.Path, resp.Status, bytes.TrimSpace(data))
}
