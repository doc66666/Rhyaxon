// Offline evidence replay only. Does not call a workstation.
package main

import (
	"archive/zip"
	"fmt"
	"github.com/doc66666/Rhyaxon/internal/webtrial"
	"io"
	"os"
)

func main() {
	a, err := zip.OpenReader(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer a.Close()
	files := map[string]string{}
	for _, f := range a.File {
		r, err := f.Open()
		if err != nil {
			panic(err)
		}
		b, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			panic(err)
		}
		files[f.Name] = string(b)
	}
	s, err := webtrial.Deploy(files, webtrial.Config{Entry: "index.html", Mount: "/shelf/"})
	if err != nil {
		panic(err)
	}
	defer s.Close()
	fmt.Println(s.URL)
	_, _ = io.Copy(io.Discard, os.Stdin)
}
