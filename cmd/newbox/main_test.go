//go:build darwin

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/uttejg/newbox/internal/adapter/output/detector"
	"github.com/uttejg/newbox/internal/core/domain"
)

func TestPreferHomebrew(t *testing.T) {
	native, intel := t.TempDir(), t.TempDir()
	for _, dir := range []string{native, intel} {
		if err := os.WriteFile(filepath.Join(dir, "brew"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, bin, path, want string }{
		{"fresh shell", native, "", native},
		{"Intel first", native, intel, native},
		{"custom fallback", t.TempDir(), intel, intel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", tc.path)
			if err := preferHomebrew(tc.bin); err != nil {
				t.Fatal(err)
			}
			p, err := (&detector.SystemDetector{}).Detect()
			if err != nil || p.PackageManager != domain.PkgMgrBrew {
				t.Fatalf("Homebrew not detected: %v, %v", p, err)
			}
			if got, err := exec.LookPath("brew"); err != nil || got != filepath.Join(tc.want, "brew") {
				t.Fatalf("brew resolved to %q, %v; want %s/brew", got, err, tc.want)
			}
		})
	}
}
