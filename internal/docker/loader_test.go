package docker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeCatalog(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const flatCatalog = `
- name: kali-cli
  description: Kali
  category: [linux-cli]
  command: docker pull kalilinux/kali-rolling
  run: docker run -it kalilinux/kali-rolling
- name: kasm
  category: [linuxserver, webapp]
  run: docker run -d kasm
`

func TestLoadDirFlat(t *testing.T) {
	got, err := LoadDir(writeCatalog(t, map[string]string{"docker.yaml": flatCatalog}))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Name != "kasm" || len(got[1].Category) != 2 {
		t.Fatalf("unexpected containers: %+v", got)
	}
}

func TestLoadDirRejectsOldGroupFormat(t *testing.T) {
	old := `
- name: Linux CLI
  description: group
  containers:
    - name: kali-cli
      run: docker run kali
`
	_, err := LoadDir(writeCatalog(t, map[string]string{"docker.yaml": old}))
	if err == nil || !strings.Contains(err.Error(), "berserk sync") {
		t.Fatalf("want old-format error, got %v", err)
	}
}

func TestLoadDirRejectsDuplicateNames(t *testing.T) {
	_, err := LoadDir(writeCatalog(t, map[string]string{
		"a.yaml": "- name: kali-cli\n  run: x\n",
		"b.yaml": "- name: kali-cli\n  run: y\n",
	}))
	if err == nil || !strings.Contains(err.Error(), "kali-cli") {
		t.Fatalf("want duplicate error, got %v", err)
	}
	_, err = LoadDir(writeCatalog(t, map[string]string{
		"a.yaml": "- name: k\n  run: x\n- name: k\n  run: y\n",
	}))
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("want same-file duplicate error, got %v", err)
	}
}

func TestLoadDirRejectsNamelessEntry(t *testing.T) {
	_, err := LoadDir(writeCatalog(t, map[string]string{"a.yaml": "- run: x\n"}))
	if err == nil {
		t.Fatal("want error for entry without name")
	}
}

func TestValidate(t *testing.T) {
	cs := []Container{{Name: "a", Category: []string{"web"}}, {Name: "b", Category: []string{"gui"}}}
	if err := Validate(cs, nil); err != nil {
		t.Errorf("no declared categories should accept anything: %v", err)
	}
	err := Validate(cs, []string{"web"})
	if err == nil || !strings.Contains(err.Error(), `"gui"`) || strings.Contains(err.Error(), `"web"`) {
		t.Errorf("got %v", err)
	}
}

func TestSearchByCategoryExact(t *testing.T) {
	cs := []Container{
		{Name: "kasm", Category: []string{"linuxserver", "webapp"}},
		{Name: "dvwa", Category: []string{"web"}},
	}
	got := SearchByCategory(cs, "WEB")
	if len(got) != 1 || got[0].Name != "dvwa" {
		t.Errorf("want only dvwa, got %+v", got)
	}
	if got := SearchByCategory(cs, "re"); len(got) != 0 {
		t.Errorf("substring must not match: %+v", got)
	}
}
