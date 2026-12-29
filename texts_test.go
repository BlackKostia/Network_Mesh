package main

import (
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"network-mesh/internal/lang"
	"network-mesh/internal/router"
)

// These tests hold the languages together: what is added in one has to be
// added in all, see TRANSLATING.md.

func readText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// partOf returns the texts of a language in a file of ui: the part "xx:" of the
// file itself, or a file of its own for the language.
func partOf(t *testing.T, name, l string) string {
	t.Helper()
	if own := strings.TrimSuffix(name, ".js") + "." + l + ".js"; fileExists(own) {
		if !strings.Contains(readText(t, "ui/index.html"), filepath.Base(own)) {
			t.Errorf("ui/index.html does not load %s", own)
		}
		return readText(t, own)
	}
	_, part, ok := strings.Cut(readText(t, name), "\n  "+l+": ")
	end := regexp.MustCompile(`\n  [\]}],`).FindStringIndex(part)
	if !ok || end == nil {
		t.Fatalf("%s has no part %s", name, l)
	}
	return part[:end[0]]
}

func fileExists(name string) bool { _, err := os.Stat(name); return err == nil }

var hole = regexp.MustCompile(`\{\w+\}`)

// holes are the places for names and numbers in a text.
func holes(s string) []string {
	l := hole.FindAllString(s, -1)
	slices.Sort(l)
	return slices.Compact(l)
}

func TestTexts(t *testing.T) {
	names := regexp.MustCompile(`const LANGUAGES = \{(.*)\}`).FindStringSubmatch(readText(t, "ui/i18n.js"))
	if names == nil {
		t.Fatal("ui/i18n.js does not name the languages")
	}
	var known []string
	for _, m := range regexp.MustCompile(`(\w+): "`).FindAllStringSubmatch(names[1], -1) {
		known = append(known, m[1])
	}
	slices.Sort(known)
	if want := slices.Sorted(slices.Values(lang.All)); !slices.Equal(known, want) {
		t.Errorf("ui/i18n.js has the languages %v, internal/lang has %v", known, want)
	}
	key := regexp.MustCompile(`(?m)(?:^\s+|", )([a-zA-Z_0-9]+): "((?:[^"\\]|\\.)*)`)
	texts := map[string]map[string]string{}
	for _, l := range lang.All {
		texts[l] = map[string]string{}
		for _, m := range key.FindAllStringSubmatch(partOf(t, "ui/i18n.js", l), -1) {
			// A repeated key would silently replace the first text.
			if _, ok := texts[l][m[1]]; ok {
				t.Errorf("%s: %s is there twice", l, m[1])
			}
			texts[l][m[1]] = m[2]
		}
		if len(texts[l]) < 1000 {
			t.Errorf("%s has only %d texts", l, len(texts[l]))
		}
	}
	for _, l := range lang.All {
		for k, text := range texts[lang.All[0]] {
			if other, ok := texts[l][k]; !ok {
				t.Errorf("%s has no text %s", l, k)
			} else if !slices.Equal(holes(text), holes(other)) {
				t.Errorf("%s: %s has other places for names than in %s", l, k, lang.All[0])
			}
		}
		for k := range texts[l] {
			if _, ok := texts[lang.All[0]][k]; !ok {
				t.Errorf("%s has no text %s", lang.All[0], k)
			}
		}
	}
	// A text that is missing shows its key instead.
	files, _ := filepath.Glob("ui/*.js")
	used := regexp.MustCompile(`\bt\((?:[^()"]*\? )?"([a-zA-Z_0-9]+)"(?: : "([a-zA-Z_0-9]+)")?[,)]`)
	n := 0
	for _, f := range files {
		for _, m := range used.FindAllStringSubmatch(readText(t, f), -1) {
			for _, k := range m[1:] {
				if n++; k != "" && texts[lang.All[0]][k] == "" {
					t.Errorf("%s: there is no text %s", f, k)
				}
			}
		}
	}
	if n < 300 {
		t.Errorf("only %d uses of texts", n)
	}
}

// TestScope: the pages share one scope, where the last of two functions with the
// same name silently takes the place of the other.
func TestScope(t *testing.T) {
	files, err := filepath.Glob("ui/*.js")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	name := regexp.MustCompile(`(?m)^(?:async )?(?:function\*?|const|let|var|class) +([\w$]+)`)
	in := map[string]string{}
	for _, f := range files {
		for _, m := range name.FindAllStringSubmatch(readText(t, f), -1) {
			if first, twice := in[m[1]]; twice {
				t.Errorf("%s is declared in %s and in %s", m[1], first, f)
			}
			in[m[1]] = f
		}
	}
}

// The help has the same topics everywhere, built from the same parts.
func TestHelp(t *testing.T) {
	part := regexp.MustCompile(`(?m)^      \["([a-z][\w-]*)", "|\{ (list|names|small|tip|warn|code|flow|go|table):`)
	var first []string
	for _, l := range lang.All {
		var parts, topics []string
		for _, m := range part.FindAllStringSubmatch(partOf(t, "ui/help.js", l), -1) {
			if slices.Contains(topics, m[1]) {
				t.Errorf("%s: two topics are called %s", l, m[1])
			}
			if m[1] != "" {
				topics = append(topics, m[1])
			}
			parts = append(parts, m[1]+m[2])
		}
		if first == nil {
			first = parts
		}
		same(t, "ui/help.js, "+l, first, parts, 100)
	}
}

// same tells where two lists begin to differ.
func same(t *testing.T, what string, want, got []string, least int) {
	t.Helper()
	if len(got) < least {
		t.Errorf("%s: only %d parts", what, len(got))
	}
	for i := range max(len(want), len(got)) {
		if i >= len(want) || i >= len(got) || want[i] != got[i] {
			around := func(l []string) []string { return l[min(len(l), max(0, i-4)):min(len(l), i+3)] }
			t.Errorf("%s: part %d differs: %q, but in the other language %q", what, i+1, around(got), around(want))
			return
		}
	}
}

func TestOwnTexts(t *testing.T) {
	verb := regexp.MustCompile(`%[a-z]`)
	for name, all := range map[string]map[string]map[string]string{"trayText": trayText, "notifyText": notifyText, "menuText": menuText} {
		for _, l := range lang.All {
			for k, text := range all[lang.All[0]] {
				if other := all[l][k]; !slices.Equal(verb.FindAllString(text, -1), verb.FindAllString(other, -1)) || other == "" {
					t.Errorf("%s: %s in %s is %q", name, k, l, other)
				}
			}
			if len(all[l]) != len(all[lang.All[0]]) {
				t.Errorf("%s has %d texts in %s", name, len(all[l]), l)
			}
		}
	}
	for _, l := range lang.All {
		if changes[l] == "" {
			t.Errorf("no list of changes in %s", l)
		}
	}
}

func TestAndroidTexts(t *testing.T) {
	const page = "android/app/src/main/assets/ui/text.js"
	text := readText(t, page)
	order := regexp.MustCompile(`const LANGS = \[(.*?)\]`).FindStringSubmatch(text)
	if order == nil {
		t.Fatal("no LANGS in " + page)
	}
	langs := strings.Split(strings.ReplaceAll(order[1], "'", ""), ", ")
	if slices.Sort(langs); !slices.Equal(langs, slices.Sorted(slices.Values(lang.All))) {
		t.Errorf("%s has the languages %v", page, langs)
	}
	one := `'(?:[^'\\]|\\.)*'`
	entries := regexp.MustCompile(`(\w+): \[(`+one+`(?:, `+one+`)*)\]`).FindAllStringSubmatch(text, -1)
	for _, m := range entries {
		l := regexp.MustCompile(one).FindAllString(m[2], -1)
		if len(l) != len(langs) {
			t.Errorf("%s: %s has %d texts", page, m[1], len(l))
		}
		for _, x := range l {
			if x == "''" || !slices.Equal(holes(x), holes(l[0])) {
				t.Errorf("%s: %s: %s does not fit %s", page, m[1], x, l[0])
			}
		}
	}
	if len(entries) < 250 {
		t.Errorf("%s: only %d texts", page, len(entries))
	}

	const res = "android/app/src/main/res/"
	entry := regexp.MustCompile(`<string name="(\w+)">(.*)</string>`)
	hole := regexp.MustCompile(`%\d\$s`)
	read := func(folder string) (out []string) {
		for _, m := range entry.FindAllStringSubmatch(readText(t, res+folder+"/strings.xml"), -1) {
			out = append(out, m[1]+" "+strings.Join(hole.FindAllString(m[2], -1), " "))
		}
		return out
	}
	for _, l := range lang.All {
		if l != "en" {
			same(t, res+"values-"+l, read("values"), read("values-"+l), 10)
		}
		if !strings.Contains(readText(t, res+"xml/languages.xml"), `android:name="`+l+`"`) {
			t.Errorf("languages.xml does not name %s", l)
		}
	}
}

// The site has every page in every language: the English one in site/pages, the
// others in a folder with the name of the language.
func TestSite(t *testing.T) {
	const root = "site/pages"
	tag := regexp.MustCompile(`(?s)<!--.*?-->|<([a-z0-9]+)((?:\s[^>]*)?)>`)
	id := regexp.MustCompile(`\s(?:id|class)="[^"]*"`)
	parts := func(name string) (out []string) {
		for _, m := range tag.FindAllStringSubmatch(readText(t, name), -1) {
			// Words in bold and in a link may fall differently.
			if m[1] != "" && m[1] != "b" && m[1] != "br" {
				out = append(out, m[1]+strings.Join(id.FindAllString(m[2], -1), ""))
			}
		}
		return out
	}
	pages := map[string]bool{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(d.Name(), "google") {
			return nil // proves to Google whose site it is, nobody reads it
		}
		if strings.HasSuffix(p, ".html") {
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if dir, rest, ok := strings.Cut(rel, "/"); ok && slices.Contains(lang.All, dir) {
				rel = rest
			}
			pages[rel] = true
			links(t, p)
			// The repository and the folder on a Mac keep the old name.
			if s := readText(t, p); strings.Contains(s, "BlackKostia/APP_NAME") || strings.Contains(s, "APP_NAME.app") {
				t.Errorf("%s: APP_NAME stands where the old name Network_Mesh is right", p)
			}
			// Whoever is thanked in the program is thanked everywhere.
			if s := readText(t, p); strings.Contains(s, "<footer") && !strings.Contains(s, "Oleksandr Syzko") && !strings.Contains(s, "Сизько Олександр Вікторович") {
				t.Errorf("%s does not name who helped with the program", p)
			}
		}
		return nil
	})
	if len(pages) < 2 {
		t.Fatalf("only %d pages", len(pages))
	}
	for page := range pages {
		first := root + "/" + page
		if !fileExists(first) {
			t.Errorf("%s has no English version", page)
			continue
		}
		for _, l := range lang.All {
			own := first
			if l != "en" {
				own = root + "/" + l + "/" + page
			}
			if !fileExists(own) {
				t.Errorf("%s is missing", own)
				continue
			}
			same(t, own, parts(first), parts(own), 50)
			text := readText(t, own)
			if !strings.Contains(text, `<html lang="`+l+`">`) {
				t.Errorf("%s does not say that it is in %s", own, l)
			}
			for _, other := range lang.All {
				if !strings.Contains(text, `<link rel="alternate" hreflang="`+other+`"`) {
					t.Errorf("%s does not lead to its version in %s", own, other)
				}
			}
		}
	}
}

// Every kind of router that the program can control is in the list for people,
// and is offered in the window that adds one.
func TestRouterList(t *testing.T) {
	window := readText(t, "ui/routers.js")
	for _, kind := range router.Kinds() {
		if !strings.Contains(window, `["`+kind+`", "`) {
			t.Errorf("ui/routers.js does not offer %s", kind)
		}
		for _, page := range []string{"site/pages/routers/index.html", "site/pages/uk/routers/index.html"} {
			if !strings.Contains(readText(t, page), `<tr id="`+kind+`">`) {
				t.Errorf("%s does not name %s", page, kind)
			}
		}
	}
	for _, l := range lang.All {
		// These texts are named by the kind, so TestTexts does not see them.
		for _, name := range []string{"rt_user_fritzbox", "rt_user_unifi", "rt_user_linksys", "rt_need_mikrotik", "rt_need_openwrt", "rt_need_netgear"} {
			if !strings.Contains(partOf(t, "ui/i18n.js", l), name+`: "`) {
				t.Errorf("%s has no text %s", l, name)
			}
		}
	}
}

// links checks where the links and pictures of a page lead.
func links(t *testing.T, page string) {
	made := []string{"icon.svg", "icon.png", "name.svg", "try"} // by site/build.sh
	for _, m := range regexp.MustCompile(`(?:href|src|poster)="([^"]*)"`).FindAllStringSubmatch(readText(t, page), -1) {
		to, frag, _ := strings.Cut(html.UnescapeString(m[1]), "#")
		to, _, _ = strings.Cut(to, "?")
		if strings.Contains(to, ":") {
			continue
		}
		file := page
		if to != "" {
			file = filepath.Join(filepath.Dir(page), to)
			if rel, _ := filepath.Rel("site/pages", file); slices.Contains(made, rel) {
				continue
			}
			if strings.HasSuffix(to, "/") {
				file += "/index.html"
			}
		}
		if !fileExists(file) {
			t.Errorf("%s: nothing at %s", page, m[1])
		} else if frag != "" && !strings.Contains(readText(t, file), `id="`+frag+`"`) {
			t.Errorf("%s: no place %s", page, m[1])
		}
	}
}

// What people read on GitHub is there in every language: README.md is in
// English, README.uk.md in Ukrainian.
func TestDocuments(t *testing.T) {
	var docs []string
	for _, dir := range []string{".", "android", "packaging"} {
		l, _ := filepath.Glob(filepath.Join(dir, "*.md"))
		docs = append(docs, l...)
	}
	other := regexp.MustCompile(`^(.*)\.([a-z]{2})\.md$`)
	heading := regexp.MustCompile("(?m)^#+ |^\\|---|^    \\S|^```")
	parts := func(name string) (out []string) {
		for _, h := range heading.FindAllString(readText(t, name), -1) {
			out = append(out, strings.TrimSpace(h[:min(len(h), 5)]))
		}
		return out
	}
	n := 0
	for _, doc := range docs {
		if m := other.FindStringSubmatch(doc); m != nil {
			if !fileExists(m[1] + ".md") {
				t.Errorf("%s has no English version", doc)
			}
			continue
		}
		if filepath.Base(doc) == "CHANGELOG.md" { // in Ukrainian itself, see TestChanges
			continue
		}
		n++
		for _, l := range lang.All {
			if l == "en" {
				continue
			}
			own := strings.TrimSuffix(doc, ".md") + "." + l + ".md"
			if !fileExists(own) {
				t.Errorf("%s is missing", own)
				continue
			}
			same(t, own, parts(doc), parts(own), 1)
			if !strings.Contains(readText(t, doc), "("+filepath.Base(own)+")") || !strings.Contains(readText(t, own), "("+filepath.Base(doc)+")") {
				t.Errorf("%s and %s do not lead to each other", doc, own)
			}
		}
	}
	if n < 5 {
		t.Errorf("only %d documents", n)
	}
}
