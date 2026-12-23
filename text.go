package main

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

func plainText(ssml string) string {
	decoder := xml.NewDecoder(strings.NewReader(ssml))
	decoder.Strict = false
	decoder.AutoClose = xml.HTMLAutoClose
	decoder.Entity = xml.HTMLEntity
	var text strings.Builder
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return strings.TrimSpace(text.String())
		}
		if err != nil {
			return ssml
		}
		switch t := token.(type) {
		case xml.CharData:
			text.Write(t)
		case xml.StartElement:
			if t.Name.Local == "break" {
				text.WriteByte(' ')
			}
		}
	}
}
