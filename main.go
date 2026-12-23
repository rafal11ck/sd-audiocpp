package main

import (
	"log"
	"net/http"
	"os"
)

func main() {
	log.SetFlags(0)
	log.SetPrefix("sd_audiocpp: ")
	var cfg *config
	var cfgErr error
	if len(os.Args) < 2 {
		cfgErr = errNoConfig
	} else {
		cfg, cfgErr = loadConfig(os.Args[1])
	}
	srv := &server{client: http.DefaultClient}
	if cfg != nil {
		srv.url = cfg.server
	}
	if err := newModule(cfg, cfgErr, srv, os.Stdin, os.Stdout).run(); err != nil {
		log.Fatal(err)
	}
}
