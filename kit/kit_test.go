package kit

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildOpenExtract(t *testing.T) {
	tmp := t.TempDir()
	app := filepath.Join(tmp, "app")
	os.MkdirAll(filepath.Join(app, "resources", "sub"), 0o755)
	os.WriteFile(filepath.Join(app, "Recall.exe"), bytes.Repeat([]byte("exe"), 1000), 0o755)
	os.WriteFile(filepath.Join(app, "resources", "sub", "ąžuolas.txt"), []byte("labas"), 0o644)
	stub := filepath.Join(tmp, "stub.exe")
	os.WriteFile(stub, append([]byte("MZ fake stub "), []byte(magic)...), 0o755) // the stub itself contains the magic text
	out := filepath.Join(tmp, "Recall-Setup.exe")
	cfg := Config{ID: "com.x.recall", Name: "Recall", Version: "1.0.2", Exe: "Recall.exe"}
	if err := Build(stub, app, cfg, out); err != nil {
		t.Fatal(err)
	}
	// a code signature added at the end must not break it
	f, _ := os.OpenFile(out, os.O_APPEND|os.O_WRONLY, 0)
	f.Write(bytes.Repeat([]byte{0x30}, 9000))
	f.Close()
	p, err := Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Config.Name != "Recall" || p.Config.Files != 2 || p.Config.Size != 3005 {
		t.Fatalf("%+v", p.Config)
	}
	dst := filepath.Join(tmp, "Programs", "Recall")
	var last int64
	if err := p.Extract(dst, func(d, tot int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if last != 3005 {
		t.Fatal("progress", last)
	}
	b, _ := os.ReadFile(filepath.Join(dst, "resources", "sub", "ąžuolas.txt"))
	if string(b) != "labas" {
		t.Fatal("content")
	}
	un := filepath.Join(tmp, "Uninstall.exe")
	if err := p.CopyStub(un); err != nil {
		t.Fatal(err)
	}
	sb, _ := os.ReadFile(un)
	orig, _ := os.ReadFile(stub)
	if !bytes.Equal(sb, orig) {
		t.Fatal("uninstaller is not the stub")
	}
	if _, err := Open(un); err != ErrNoPayload {
		t.Fatal("uninstaller should have no payload", err)
	}
}

func TestZipSlip(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.Create("../evil.txt")
	w.Write([]byte("x"))
	zw.Close()
	zr, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err := extract(zr, t.TempDir(), 0, nil); err == nil {
		t.Fatal("zip slip allowed")
	}
}

func TestMissingExe(t *testing.T) {
	tmp := t.TempDir()
	os.WriteFile(filepath.Join(tmp, "a.txt"), []byte("a"), 0o644)
	stub := filepath.Join(t.TempDir(), "s")
	os.WriteFile(stub, []byte("MZ"), 0o644)
	if err := Build(stub, tmp, Config{Exe: "X.exe"}, filepath.Join(t.TempDir(), "o")); err == nil {
		t.Fatal("missing exe accepted")
	}
}
