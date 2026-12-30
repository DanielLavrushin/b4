package uicheck

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestEveryPasswordFieldHasTheEyeOfTheSecretField(t *testing.T) {
	password := regexp.MustCompile(`type=("password"|\{[^}]*"password"[^}]*\})`)
	const home = "components/common/B4SecretField.tsx"
	if !password.MatchString(readUI(t, home)) {
		t.Fatalf("%s no longer renders a password input, so this check looks for the wrong pattern", home)
	}
	err := filepath.WalkDir(uiSrc, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".tsx") {
			return err
		}
		rel, err := filepath.Rel(uiSrc, path)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if filepath.ToSlash(rel) != home && password.Match(raw) {
			t.Errorf("%s renders its own password input, which has no button to show what was typed: use B4SecretField", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTheSecretFieldNeedsTheSnackbarOnlyForItsCopyButton(t *testing.T) {
	src := readUI(t, "components/common/B4SecretField.tsx")
	_, field, found := strings.Cut(src, "export const B4SecretField = ")
	if !found {
		t.Fatal("B4SecretField.tsx does not export B4SecretField as a const")
	}
	if strings.Contains(field, "useSnackbar(") {
		t.Error("B4SecretField calls useSnackbar itself, and the login page renders it outside SnackbarProvider, where that hook throws")
	}
	if !strings.Contains(readUI(t, "components/auth/LoginForm.tsx"), "copyable={false}") {
		t.Error("the login form's password field offers Copy, whose snackbar has no provider on the login page")
	}
}

func TestAnEmptiedSecretFieldMasksTheNextSecret(t *testing.T) {
	if !strings.Contains(readUI(t, "components/common/B4SecretField.tsx"), "if (shown && !value) setShown(false);") {
		t.Error("B4SecretField stays revealed after its value is emptied, so the next password typed into it shows in clear text without a click on the eye")
	}
}
