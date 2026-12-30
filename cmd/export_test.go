package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const exportSecret = "apiVersion: v1\nkind: Config\nusers:\n- name: john\n  user:\n    token: fake-token\n"

// setupExport isole KMGR_DIR avec un contexte john@prod et remet les globales en état.
func setupExport(t *testing.T) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("KMGR_DIR", base)
	configs := filepath.Join(base, "configs")
	if err := os.MkdirAll(configs, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configs, "kubeconfig_john@prod.yaml"), []byte(exportSecret), 0600); err != nil {
		t.Fatal(err)
	}
	oldFile, oldChmod := exportFile, chmodFile
	t.Cleanup(func() { exportFile, chmodFile = oldFile, oldChmod })
}

// export lance `kmgr export john@prod` (avec --file si dest != "") et capture stdout.
func export(t *testing.T, dest string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	exportFile = dest
	runErr := runExport(nil, []string{"john@prod"})
	os.Stdout = stdout
	_ = w.Close()
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out), runErr
}

func existingFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Errorf("contenu = %q, attendu %q", got, content)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != mode {
		t.Errorf("droits = %o, attendu %o", fi.Mode().Perm(), mode)
	}
}

func skipWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("droits Unix sans objet sous Windows")
	}
}

func TestExportNewFile(t *testing.T) {
	setupExport(t)
	dest := filepath.Join(t.TempDir(), "out.yaml")
	if _, err := export(t, dest); err != nil {
		t.Fatal(err)
	}
	assertFile(t, dest, exportSecret, 0600)
}

// Le fichier existant est plus long que le nouveau contenu : rien ne doit en rester.
func TestExportExistingFile(t *testing.T) {
	setupExport(t)
	dest := existingFile(t, strings.Repeat("ancien contenu\n", 100), 0644)
	if _, err := export(t, dest); err != nil {
		t.Fatal(err)
	}
	assertFile(t, dest, exportSecret, 0600)
}

func TestExportRestrictsBeforeWriting(t *testing.T) {
	skipWindows(t)
	setupExport(t)
	dest := existingFile(t, "ancien\n", 0644)

	called := false
	chmodFile = func(f *os.File, mode os.FileMode) error {
		called = true
		data, err := os.ReadFile(dest)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "fake-token") {
			t.Error("identifiants écrits avant la réduction des droits")
		}
		return f.Chmod(mode)
	}
	if _, err := export(t, dest); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Error("droits jamais réduits")
	}
}

func TestExportWarnsWhenPermissionsStayOpen(t *testing.T) {
	skipWindows(t)
	cases := map[string]error{
		"chmod en échec":   errors.New("operation not permitted"),
		"chmod sans effet": nil,
	}
	for name, chmodErr := range cases {
		t.Run(name, func(t *testing.T) {
			setupExport(t)
			dest := existingFile(t, "ancien\n", 0644)
			chmodFile = func(*os.File, os.FileMode) error { return chmodErr }

			out, err := export(t, dest)
			if err != nil {
				t.Fatalf("l'export doit réussir : %v", err)
			}
			if !strings.Contains(out, "permissions 0600 non appliquées") {
				t.Errorf("avertissement absent : %q", out)
			}
			assertFile(t, dest, exportSecret, 0644)
		})
	}
}

// Le lien est suivi, comme avant : c'est sa cible qui reçoit le contenu et les droits.
func TestExportSymlink(t *testing.T) {
	skipWindows(t)
	setupExport(t)
	target := existingFile(t, "ancien\n", 0644)
	link := filepath.Join(t.TempDir(), "link.yaml")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := export(t, link); err != nil {
		t.Fatal(err)
	}
	assertFile(t, target, exportSecret, 0600)
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Error("le lien symbolique a été remplacé")
	}
}

// Un fichier en lecture seule reste une erreur : ni contenu ni droits modifiés.
func TestExportReadOnlyFile(t *testing.T) {
	skipWindows(t)
	if os.Geteuid() == 0 {
		t.Skip("root écrit malgré la lecture seule")
	}
	setupExport(t)
	dest := existingFile(t, "ancien\n", 0444)
	if _, err := export(t, dest); err == nil {
		t.Fatal("erreur attendue")
	}
	assertFile(t, dest, "ancien\n", 0444)
}

func TestExportDevNull(t *testing.T) {
	skipWindows(t)
	setupExport(t)
	before, err := os.Stat(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	chmodFile = func(*os.File, os.FileMode) error {
		t.Error("chmod appelé sur une cible non ordinaire")
		return nil
	}
	out, err := export(t, os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "permissions") {
		t.Errorf("avertissement inattendu : %q", out)
	}
	after, err := os.Stat(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode() != after.Mode() {
		t.Errorf("droits de %s modifiés : %v → %v", os.DevNull, before.Mode(), after.Mode())
	}
}

func TestExportStdout(t *testing.T) {
	setupExport(t)
	out, err := export(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if out != exportSecret {
		t.Errorf("stdout = %q, attendu le fichier source tel quel", out)
	}
}
