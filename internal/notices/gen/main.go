// Command gen collects the licenses of everything that the program is built
// from: go generate ./internal/notices. With -check it only compares.
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"network-mesh/internal/notices"
)

// The program as build.sh and android/build-core.sh build it.
var targets = []struct{ system, arch, tags, dir string }{
	{"linux", "amd64", "desktop,production,webkit2_41", "."},
	{"linux", "amd64", "headless", "."},
	{"linux", "arm64", "headless", "."},
	{"windows", "amd64", "desktop,production", "."},
	{"darwin", "amd64", "desktop,production", "."},
	{"darwin", "arm64", "desktop,production", "."},
	{"android", "arm64", "zerotier", "./android/core"},
	{"android", "arm", "zerotier", "./android/core"},
}

//go:embed texts
var texts embed.FS

// Parts of the Android app that are no Go modules, see android/zerotier.sh and
// android/app/build.gradle.kts. The name of a file says where the text is, and
// "" stands for the plain Apache License.
var android = []struct{ name, version, license, file string }{
	{"ZeroTierOne", "1.16.2", "MPL-2.0", "zerotier.txt"},
	{"prometheus-cpp-lite", "1.0", "MIT", "prometheus-cpp-lite.txt"},
	{"http-client-lite", "", "MIT", "http-client-lite.txt"},
	{"JSON for Modern C++", "", "MIT", "nlohmann.txt"},
	{"OpenTelemetry C++ API", "", "Apache-2.0", ""},
	{"ZXing", "", "Apache-2.0", ""},
	{"zxing-android-embedded", "4.3.0", "Apache-2.0", ""},
	{"AndroidX", "", "Apache-2.0", ""},
	{"Kotlin", "", "Apache-2.0", ""},
}

// Several licenses in one file.
var mixed = map[string]string{"github.com/klauspost/compress": "BSD-3-Clause, Apache-2.0, MIT"}

var fileRE = regexp.MustCompile(`(?i)^(licen[sc]e|copying|notice|patents)([-.](md|txt|mit|apache))?$`)

type pkg struct {
	Dir      string
	Standard bool
	Module   *struct {
		Path, Version, Dir string
		Main               bool
	}
}

type collector struct {
	list  notices.List
	parts map[string]*notices.Part
	place map[string]int // of a text, without its spaces
}

func (c *collector) text(s string) int {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\f", ""))
	key := strings.Join(strings.Fields(s), " ")
	i, ok := c.place[key]
	if !ok {
		i = len(c.list.Texts)
		c.place[key] = i
		c.list.Texts = append(c.list.Texts, s)
	}
	return i
}

func (c *collector) add(system, name, version string, texts []string, license string) error {
	p := c.parts[name]
	if p == nil {
		p = &notices.Part{Name: name, Version: version, License: license}
		c.parts[name] = p
	}
	if !slices.Contains(p.On, system) {
		p.On = append(p.On, system)
	}
	for _, t := range texts {
		if i := c.text(t); !slices.Contains(p.Texts, i) {
			p.Texts = append(p.Texts, i)
		}
	}
	if len(p.Texts) == 0 || p.License == "" {
		return fmt.Errorf("%s: no known license", name)
	}
	return nil
}

// kind recognizes the usual licenses.
func kind(text string) string {
	s := strings.ToLower(strings.Join(strings.Fields(text), " "))
	has := func(part string) bool { return strings.Contains(s, part) }
	switch {
	case has("gnu lesser general public") || has("affero"):
		return "" // to be looked at
	case has("gnu general public license") && has("version 3"):
		return "GPL-3.0"
	case has("gnu general public"):
		return ""
	case has("mozilla public license"):
		return "MPL-2.0"
	case has("apache license") && has("version 2.0"):
		return "Apache-2.0"
	case has("redistribution and use in source and binary forms") && (has("neither the name") || has("may not be used to endorse")):
		return "BSD-3-Clause"
	case has("redistribution and use in source and binary forms"):
		return "BSD-2-Clause"
	case has("permission to use, copy, modify, and") && has("distribute this software for any purpose"):
		return "ISC"
	case has("permission is hereby granted, free of charge"):
		return "MIT"
	}
	return ""
}

// licenses reads the files beside a package and in the folders above it, up to
// the root of its module.
func licenses(dir, root string) (out []string, name string, err error) {
	for {
		files, err := os.ReadDir(dir)
		if err != nil {
			return nil, "", err
		}
		for _, f := range files {
			if f.IsDir() || !fileRE.MatchString(f.Name()) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(dir, f.Name()))
			if err != nil {
				return nil, "", err
			}
			out = append(out, string(b))
			if k := kind(string(b)); dir == root && k != "" && name == "" {
				name = k
			}
		}
		if dir == root {
			return out, name, nil
		}
		up := filepath.Dir(dir)
		if up == dir {
			return nil, "", errors.New(dir + " is not in " + root)
		}
		dir = up
	}
}

func collect() (notices.List, error) {
	c := collector{parts: map[string]*notices.Part{}, place: map[string]int{}}
	for _, t := range targets {
		cmd := exec.Command("go", "list", "-e", "-deps", "-json=Dir,Standard,Module", "-tags", t.tags, t.dir)
		cmd.Env = append(os.Environ(), "GOOS="+t.system, "GOARCH="+t.arch, "CGO_ENABLED=1", "GOFLAGS=")
		cmd.Stderr = os.Stderr
		b, err := cmd.Output()
		if err != nil {
			return c.list, err
		}
		for d := json.NewDecoder(bytes.NewReader(b)); d.More(); {
			var p pkg
			if err := d.Decode(&p); err != nil {
				return c.list, err
			}
			if p.Module == nil || p.Module.Main {
				continue
			}
			texts, name, err := licenses(p.Dir, p.Module.Dir)
			if m := mixed[p.Module.Path]; m != "" {
				name = m
			}
			if err == nil && name == "GPL-3.0" { // its file only points to the text
				var b []byte
				b, err = os.ReadFile("LICENSE")
				texts = append(texts, string(b))
			}
			if err == nil {
				err = c.add(t.system, p.Module.Path, p.Module.Version, texts, name)
			}
			if err != nil {
				return c.list, err
			}
		}
		b, err = os.ReadFile(filepath.Join(runtime.GOROOT(), "LICENSE"))
		if err == nil {
			err = c.add(t.system, "Go", "", []string{string(b)}, kind(string(b)))
		}
		if err != nil {
			return c.list, err
		}
	}
	apache, err := texts.ReadFile("texts/apache.txt")
	if err != nil {
		return c.list, err
	}
	for _, x := range android {
		b := apache
		if x.file != "" {
			if b, err = texts.ReadFile("texts/" + x.file); err != nil {
				return c.list, err
			}
		}
		if err := c.add("android", x.name, x.version, []string{string(b)}, x.license); err != nil {
			return c.list, err
		}
	}
	for _, p := range c.parts {
		c.list.Parts = append(c.list.Parts, *p)
	}
	slices.SortFunc(c.list.Parts, func(a, b notices.Part) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return c.list, nil
}

func encode(l notices.List) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", " ")
	if err := e.Encode(l); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

func main() {
	log.SetFlags(0)
	check := flag.Bool("check", false, "only tell whether the files are up to date")
	flag.Parse()
	mod, err := exec.Command("go", "env", "GOMOD").Output()
	if err == nil {
		err = os.Chdir(filepath.Dir(strings.TrimSpace(string(mod))))
	}
	if err != nil {
		log.Fatal(err)
	}
	l, err := collect()
	if err != nil {
		log.Fatal(err)
	}
	phone := append([]byte("// Written by internal/notices/gen.\n\"use strict\";\nconst NOTICES = "), bytes.TrimSpace(encode(l.On("android")))...)
	for file, b := range map[string][]byte{
		"internal/notices/notices.json":             encode(l),
		"android/app/src/main/assets/ui/notices.js": append(phone, ";\n"...),
	} {
		if *check {
			if old, _ := os.ReadFile(file); !bytes.Equal(old, b) {
				log.Fatal(file, " is out of date: go generate ./internal/notices")
			}
		} else if err := os.WriteFile(file, b, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}
