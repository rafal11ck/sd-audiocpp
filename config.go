package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/pemistahl/lingua-go"
)

type voice struct {
	language string
	symbolic string
	name     string
}

type engine struct {
	pkg     string
	options map[string]string
	prefix  string
}

type config struct {
	server       string
	voices       []voice
	defaultVoice string
	engines      map[string]*engine
	detector     lingua.LanguageDetector
}

func loadConfig(path string) (*config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	cfg, err := parseConfig(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func parseConfig(r io.Reader) (*config, error) {
	cfg := &config{server: "http://127.0.0.1:8080", engines: map[string]*engine{}}
	prefixes := map[string]string{}
	scanner := bufio.NewScanner(r)
	for n := 1; scanner.Scan(); n++ {
		args, err := splitArgs(scanner.Text())
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		if len(args) == 0 {
			continue
		}
		if err := cfg.apply(args, prefixes); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	for name, prefix := range prefixes {
		e, ok := cfg.engines[name]
		if !ok {
			return nil, fmt.Errorf("AudiocppVoicePrefix %q: no AudiocppVoice with that name", name)
		}
		e.prefix = prefix
	}
	if len(cfg.voices) == 0 {
		return nil, fmt.Errorf("no AddVoice lines")
	}
	for _, v := range cfg.voices {
		if cfg.engines[v.name] == nil {
			return nil, fmt.Errorf("AddVoice %q: no AudiocppVoice with that name", v.name)
		}
	}
	cfg.detector = buildDetector(cfg.voices)
	return cfg, nil
}

func (c *config) apply(args []string, prefixes map[string]string) error {
	directive, args := args[0], args[1:]
	switch directive {
	case "AddVoice":
		if len(args) != 3 {
			return fmt.Errorf("AddVoice takes language, symbolic name and name")
		}
		c.voices = append(c.voices, voice{language: args[0], symbolic: args[1], name: args[2]})
	case "DefaultVoice":
		if len(args) != 1 {
			return fmt.Errorf("DefaultVoice takes a name")
		}
		c.defaultVoice = args[0]
	case "AudiocppServer":
		if len(args) != 1 {
			return fmt.Errorf("AudiocppServer takes a URL")
		}
		c.server = strings.TrimSuffix(args[0], "/")
	case "AudiocppVoice":
		if len(args) < 2 {
			return fmt.Errorf("AudiocppVoice takes a name, a package and options")
		}
		e := &engine{pkg: args[1], options: map[string]string{}}
		for _, option := range args[2:] {
			key, value, ok := strings.Cut(option, "=")
			if !ok || key == "" {
				return fmt.Errorf("AudiocppVoice %q: option %q is not key=value", args[0], option)
			}
			e.options[key] = value
		}
		c.engines[args[0]] = e
	case "AudiocppVoicePrefix":
		if len(args) != 2 {
			return fmt.Errorf("AudiocppVoicePrefix takes a name and a prefix")
		}
		prefixes[args[0]] = args[1]
	default:
		return fmt.Errorf("unknown directive %s", directive)
	}
	return nil
}

func splitArgs(line string) ([]string, error) {
	var args []string
	for {
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			return args, nil
		}
		if line[0] != '"' {
			end := strings.IndexAny(line, " \t")
			if end < 0 {
				end = len(line)
			}
			args = append(args, line[:end])
			line = line[end:]
			continue
		}
		var arg strings.Builder
		i := 1
		for ; i < len(line) && line[i] != '"'; i++ {
			if line[i] == '\\' && i+1 < len(line) {
				i++
			}
			arg.WriteByte(line[i])
		}
		if i == len(line) {
			return nil, fmt.Errorf("unterminated quote")
		}
		args = append(args, arg.String())
		line = line[i+1:]
	}
}

func primaryLanguage(tag string) string {
	tag, _, _ = strings.Cut(tag, "-")
	tag, _, _ = strings.Cut(tag, "_")
	return strings.ToLower(tag)
}

func buildDetector(voices []voice) lingua.LanguageDetector {
	seen := map[lingua.IsoCode639_1]bool{}
	var codes []lingua.IsoCode639_1
	for _, v := range voices {
		code := lingua.GetIsoCode639_1FromValue(primaryLanguage(v.language))
		if code == lingua.UnknownIsoCode639_1 || seen[code] {
			continue
		}
		seen[code] = true
		codes = append(codes, code)
	}
	if len(codes) < 2 {
		return nil
	}
	return lingua.NewLanguageDetectorBuilder().FromIsoCodes639_1(codes...).Build()
}

func (c *config) pick(text string, settings map[string]string, detect bool) voice {
	language := primaryLanguage(settings["language"])
	if detect && c.detector != nil {
		if detected, ok := c.detector.DetectLanguageOf(text); ok {
			language = strings.ToLower(detected.IsoCode639_1().String())
		}
	}
	matches := []func(voice) bool{
		func(v voice) bool {
			return v.name == settings["synthesis_voice"] && primaryLanguage(v.language) == language
		},
		func(v voice) bool {
			return strings.EqualFold(v.symbolic, settings["voice"]) && primaryLanguage(v.language) == language
		},
		func(v voice) bool { return primaryLanguage(v.language) == language },
		func(v voice) bool { return v.name == c.defaultVoice },
		func(voice) bool { return true },
	}
	for _, match := range matches {
		for _, v := range c.voices {
			if match(v) {
				return v
			}
		}
	}
	panic("config without voices")
}
