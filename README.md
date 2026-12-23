# sd-audiocpp

sd-audiocpp is a Speech Dispatcher output module that speaks through an
audio.cpp server. Speech Dispatcher is the speech service that Linux programs
such as Firefox, Okular, Orca and `spd-say` use to read text aloud. With this
module installed, those programs speak with the TTS models that
[audio.cpp](https://github.com/0xShug0/audio.cpp) runs.

## Architecture

```mermaid
flowchart LR
    clients["Firefox, Okular, Orca, spd-say"]
    speechd["speech-dispatcher"]
    sound["PipeWire or PulseAudio"]
    subgraph project["sd_audiocpp (this project)"]
        direction TB
        protocol["module protocol<br/>module.go"]
        picker["language and voice<br/>config.go, lingua-go"]
        client["audio.cpp client<br/>server.go, wav.go"]
        protocol --> picker --> client
    end
    conf[/"audiocpp.conf"/]
    server["audiocpp_server"]
    models[("model files")]
    hub["Hugging Face, ModelScope"]

    clients -- SSIP --> speechd
    speechd <-- "module protocol<br/>stdin, stdout" --> protocol
    speechd -- PCM --> sound
    conf -.-> picker
    client <-- "HTTP, SSE" --> server
    server --- models
    server -- download --> hub

    classDef ours fill:#ffd166,stroke:#b7791f,color:#000
    classDef file fill:#eeeeee,stroke:#888,color:#000
    class protocol,picker,client ours
    class conf,models file
    style project fill:#fff4d6,stroke:#b7791f,stroke-width:2px
```

[Speech Dispatcher](https://github.com/brailcom/speechd) starts the module as
a child process and talks to it over stdin and stdout, using the output module
protocol from its manual. The module has three parts. `module.go` speaks that
protocol: it takes settings and messages and sends back events and audio.
`config.go` reads `audiocpp.conf`, detects the language of each message with
[lingua-go](https://github.com/pemistahl/lingua-go) and picks a voice.
`server.go` and `wav.go` talk to the audio.cpp server over HTTP and decode the
audio it streams back. The server keeps the model files and downloads missing
ones from Hugging Face or ModelScope. Speech Dispatcher plays the audio itself,
through PipeWire or PulseAudio.

For each message the module:

1. detects the language of the text among the languages that have voices in
   the config, and falls back to the language Speech Dispatcher sent;
2. picks a voice for that language: the voice the client asked for if it
   speaks that language, otherwise the first voice for that language;
3. asks the server to load the voice's package with `POST /v1/models/load`.
   If the package is not installed, it starts `POST /v1/ui/models/install` and
   waits for the download to finish;
4. streams the audio from `POST /v1/tasks/stream` and passes it to Speech
   Dispatcher.

When Speech Dispatcher sends STOP, the module closes the stream and the server
stops generating the rest of the text.

## What it solves

Programs that use Speech Dispatcher cannot reach audio.cpp models without a
module. This one connects them and handles what a shell command in Speech
Dispatcher's generic module cannot:

- It detects the language of each message. Firefox picks a voice by name and
  never sets a language, and `spd-say` without `-l` sends the default language
  whatever the text is in.
- It downloads a missing model the first time a voice needs it.
- Stopping speech also stops generation on the server, so skipping a line
  frees the model for the next one.
- It reads the sample rate from the audio, so the config names only voices and
  models.

## Requirements

- Speech Dispatcher 0.11 or newer, the first version that plays audio sent
  back by a module. Tested with 0.12.1.
- An audio.cpp server built with the native model manager
  (`-DAUDIOCPP_BUILD_NATIVE_MODEL_MANAGER=ON`) and started with
  `--ui --ui-management`. Loading packages by name and downloading them use
  endpoints that only exist in that mode. Tested with audio.cpp commit
  d7d8dd2.
- Models that can stream. The module loads every package in streaming mode.
- Go 1.26 or newer and make, to build.

## Install

```
make
sudo make install
```

`make install` puts `sd_audiocpp` in Speech Dispatcher's module directory,
which it reads from `pkg-config --variable=modulebindir speech-dispatcher`, and
the default config in `/etc/speech-dispatcher/modules/audiocpp.conf`. Packagers
can set `DESTDIR`, `PREFIX`, `SYSCONFDIR`, `MODULEBINDIR` and `MODULECONFDIR`.
`make check` runs the tests.

To install for one user without root, use the directories Speech Dispatcher
searches in your home:

```
make install MODULEBINDIR=$HOME/.local/libexec/speech-dispatcher-modules \
    MODULECONFDIR=$HOME/.config/speech-dispatcher/modules
```

Then select the module in `~/.config/speech-dispatcher/speechd.conf` and
restart Speech Dispatcher:

```
DefaultModule "audiocpp"
```

The module has no systemd unit of its own, because Speech Dispatcher starts and
stops it.

`flake.nix` builds the same Makefile targets for Nix as
`packages.<system>.default`.

## Running the server

The module expects an audio.cpp server at `http://127.0.0.1:8080` unless the
config names another one. `contrib/systemd/` has user units that start the
server on the first connection and stop it after five idle minutes.
`audiocpp-proxy.socket` listens on 127.0.0.1:8080, `audiocpp-proxy.service`
runs `systemd-socket-proxyd` to forward connections to the server's unix
socket, and `audiocpp.service` runs `audiocpp_server` until the proxy stops
needing it. The server unit uses curl to wait until the server answers.

Copy the units to `~/.config/systemd/user/`, change `ExecStart` in
`audiocpp.service` to your `audiocpp_server` path and GPU backend (the example
uses `--backend vulkan`), then run:

```
systemctl --user enable --now audiocpp-proxy.socket
```

The server keeps models in `~/.local/share/audiocpp`.

## NixOS

The flake has a NixOS module, `nixosModules.default`. It installs
`sd_audiocpp` for all users, and with `audiocppServer.enable` it adds the same
user units as `contrib/systemd/`, so each user gets their own audio.cpp server
and models. The config stays per user, in
`~/.config/speech-dispatcher/modules/audiocpp.conf`.

```nix
imports = [ inputs.sd-audiocpp.nixosModules.default ];

services.sd-audiocpp = {
  enable = true;
  audiocppServer = {
    enable = true;
    package = inputs.audiocpp.packages.${pkgs.stdenv.hostPlatform.system}.vulkan;
    extraArgs = [ "--backend" "vulkan" ];
  };
};
```

Speech Dispatcher looks for module binaries in its own module directory, which
is read-only in the Nix store, and in each user's
`~/.local/libexec/speech-dispatcher-modules`. The module therefore starts it
with `-m` pointing at a directory that links Speech Dispatcher's modules and
`sd_audiocpp` together.

## Config

The file uses the Speech Dispatcher module config syntax: one directive per
line, arguments in double quotes, `#` starts a comment.

| Directive | Meaning |
|---|---|
| `AddVoice "<language>" "<symbolic name>" "<name>"` | A voice, as in other Speech Dispatcher modules. The language is an ISO 639-1 code. |
| `DefaultVoice "<name>"` | The voice to use when no voice matches the language. |
| `AudiocppVoice "<name>" "<package>" ["<option>=<value>" ...]` | The audio.cpp package that speaks the voice and the request options sent with every message. |
| `AudiocppVoicePrefix "<name>" "<text>"` | Text put in front of every message, for models that read instructions from the text. |
| `AudiocppServer "<url>"` | The server. Defaults to `http://127.0.0.1:8080`. |

Package names and options come from audio.cpp: `audiocpp_model_manager list`
shows the packages, and the model docs list the options. The default config
installed by `make install` is this:

```
AddVoice "en" "MALE1" "Ryan"
AddVoice "en" "FEMALE1" "Serena"
AddVoice "pl" "MALE1" "Polski"
DefaultVoice "Ryan"

AudiocppVoice "Ryan" "qwen3_tts_1_7b_customvoice_q8_0" "voice_id=Ryan"
AudiocppVoice "Serena" "qwen3_tts_1_7b_customvoice_q8_0" "voice_id=Serena"
AudiocppVoice "Polski" "voxcpm2_q8_0" "retry_badcase=false"
AudiocppVoicePrefix "Polski" "(A calm adult male voice, clear and natural)"
```

VoxCPM2 needs `retry_badcase=false` to stream and takes a voice description in
parentheses at the start of the text.

Speech Dispatcher reads this file when it starts the module. After editing it,
run `systemctl --user reload speech-dispatcher` to restart the modules with the
new config.

## Name

Speech Dispatcher loads module binaries named `sd_<module>`, and modules are
named after the engine they drive, such as `sd_espeak-ng` and `sd_rhvoice`. The
engine here is audio.cpp. The module is written in Go.

## Limits

Rate, pitch and volume from Speech Dispatcher are ignored, and SSML marks are
not reported back.
