package plugin

import (
	"archive/zip"
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadFrogExtensionSeedInstallVerifyAndMDP(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	// 1. SeedMarketItems exposes readfrog as a non-official extension card.
	var found *MarketItem
	for _, it := range SeedMarketItems() {
		if it.ID == "readfrog" {
			cp := it
			found = &cp
			break
		}
	}
	if found == nil {
		t.Fatal("SeedMarketItems missing readfrog extension")
	}
	if !found.IsExtension() || found.Group != GroupExtension || found.Official {
		t.Fatalf("unexpected readfrog MarketItem flags: %+v", *found)
	}
	if len(found.IconPNG) == 0 || !strings.Contains(found.DownloadURL, "Jiangshishou/mydouyin-plugins") {
		t.Fatalf("unexpected readfrog MarketItem icon/downloadUrl: iconLen=%d url=%q", len(found.IconPNG), found.DownloadURL)
	}

	// 2. readfrog is NOT pre-mounted automatically in a fresh Registry.
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir: filepath.Join(t.TempDir(), "plugins"),
		ProfileDir: filepath.Join(t.TempDir(), "profile"),
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()
	if _, exists := reg.Manifest("readfrog"); exists {
		t.Fatal("readfrog must not be preinstalled before market install")
	}

	// 3. BuiltinBundle("readfrog") installs, compiles on moejs, and passes extension Verify.
	bundle, ok := BuiltinBundle("readfrog")
	if !ok {
		t.Fatal("BuiltinBundle(readfrog) returned false")
	}
	m, err := reg.Install(bundle)
	if err != nil {
		t.Fatalf("Install(readfrog): %v", err)
	}
	if m.ID != "readfrog" || !m.IsExtension() || !m.MatchesAlias("陪读蛙") || m.Builtin {
		t.Fatalf("unexpected installed readfrog manifest: %+v", m)
	}

	inst, err := reg.Open("readfrog")
	if err != nil {
		t.Fatalf("Open(readfrog): %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ext, ok := inst.(ExtensionInstance)
	if !ok {
		t.Fatal("scriptInstance does not implement ExtensionInstance")
	}
	info, err := ext.ExtensionInfo(ctx)
	if err != nil {
		t.Fatalf("ExtensionInfo: %v", err)
	}
	if info.ID != "readfrog" || info.Kind != "subtitle_translator" || len(info.Capabilities) < 4 {
		t.Fatalf("unexpected ExtensionInfo: %+v", info)
	}

	rep := Verify(ctx, inst, true)
	if !rep.OK || len(rep.Steps) != 2 || rep.Steps[1].Name != "extension" || !rep.Steps[1].OK {
		t.Fatalf("Verify(readfrog) = %+v", rep)
	}

	// 4. .mdp zip archive round-trip via BundleFromZipBytes + Uninstall.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for rel, data := range bundle.Files {
		w, err := zw.Create("readfrog/" + rel)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	mw, err := zw.Create("readfrog/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mw.Write(bundle.ManifestJSON); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipBundle, err := BundleFromZipBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("BundleFromZipBytes: %v", err)
	}
	if zipBundle.ID != "readfrog" {
		t.Fatalf("zipBundle.ID = %q, want readfrog", zipBundle.ID)
	}
	if err := reg.Uninstall("readfrog"); err != nil {
		t.Fatalf("Uninstall(readfrog): %v", err)
	}
	if _, exists := reg.Manifest("readfrog"); exists {
		t.Fatal("readfrog still present after Uninstall")
	}
}
