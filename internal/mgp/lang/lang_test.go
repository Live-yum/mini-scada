package lang

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLanguageTableIsOptional(t *testing.T) {
	t.Setenv("MINISCADA_MGP_LANGUAGE_FILE", "")
	got, missing, err := Resolve("@42@ @1@ @42@")
	if err != nil || got != "@42@ @1@ @42@" || len(missing) != 2 || missing[0] != 1 || missing[1] != 42 {
		t.Fatal(got, missing, err)
	}
	path := filepath.Join(t.TempDir(), "example.ini")
	if err := os.WriteFile(path, []byte("1=Demo\n2=A\n2=B\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MINISCADA_MGP_LANGUAGE_FILE", path)
	table, err := loadLanguageTables()
	if err != nil || len(table) != 1 || table[1] != "Demo" {
		t.Fatal(table, err)
	}
}
