PREFIX ?= /usr/local
SYSCONFDIR ?= /etc
MODULEBINDIR ?= $(shell pkg-config --variable=modulebindir speech-dispatcher 2>/dev/null || echo $(PREFIX)/libexec/speech-dispatcher-modules)
MODULECONFDIR ?= $(SYSCONFDIR)/speech-dispatcher/modules
GO ?= go

sd_audiocpp: go.mod go.sum $(wildcard *.go)
	$(GO) build -o $@ .

check:
	$(GO) test ./...

install: sd_audiocpp
	install -D -m 755 sd_audiocpp $(DESTDIR)$(MODULEBINDIR)/sd_audiocpp
	install -D -m 644 audiocpp.conf $(DESTDIR)$(MODULECONFDIR)/audiocpp.conf

uninstall:
	rm -f $(DESTDIR)$(MODULEBINDIR)/sd_audiocpp $(DESTDIR)$(MODULECONFDIR)/audiocpp.conf

clean:
	rm -f sd_audiocpp

.PHONY: check install uninstall clean
