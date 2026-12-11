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

func TestReadFrogExtensionPreinstalledHotUpdateAndUninstall(t *testing.T) {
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

	// 2. readfrog is preinstalled automatically in a fresh Registry.
	pluginsDir := filepath.Join(t.TempDir(), "plugins")
	profileDir := filepath.Join(t.TempDir(), "profile")
	reg, err := NewRegistry(RegistryOptions{
		PluginsDir: pluginsDir,
		ProfileDir: profileDir,
	})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	defer reg.Close()

	m, exists := reg.Manifest("readfrog")
	if !exists {
		t.Fatal("readfrog should be preinstalled automatically in fresh Registry")
	}
	if m.ID != "readfrog" || !m.IsExtension() || !m.MatchesAlias("陪读蛙") || !m.Builtin {
		t.Fatalf("unexpected preinstalled readfrog manifest: %+v", m)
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

	// 3. Hot-update via .mdp archive (v1.0.1) overrides preinstalled v1.0.0.
	bundle, ok := BuiltinBundle("readfrog")
	if !ok {
		t.Fatal("BuiltinBundle(readfrog) returned false")
	}
	updatedManifest := strings.Replace(string(bundle.ManifestJSON), `"version": "1.0.0"`, `"version": "1.0.1"`, 1)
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
	if _, err := mw.Write([]byte(updatedManifest)); err != nil {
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
	updManifest, err := reg.Install(zipBundle)
	if err != nil {
		t.Fatalf("Install(readfrog 1.0.1): %v", err)
	}
	if updManifest.Version != "1.0.1" || updManifest.Builtin {
		t.Fatalf("expected external v1.0.1 override, got %+v", updManifest)
	}

	// 4. Uninstall removes readfrog and persists across fresh Registry reload (.uninstalled.json).
	if err := reg.Uninstall("readfrog"); err != nil {
		t.Fatalf("Uninstall(readfrog): %v", err)
	}
	if _, exists := reg.Manifest("readfrog"); exists {
		t.Fatal("readfrog still present after Uninstall")
	}
	reg2, err := NewRegistry(RegistryOptions{
		PluginsDir: pluginsDir,
		ProfileDir: profileDir,
	})
	if err != nil {
		t.Fatalf("NewRegistry after Uninstall: %v", err)
	}
	defer reg2.Close()
	if _, exists := reg2.Manifest("readfrog"); exists {
		t.Fatal("readfrog resurrected after Uninstall on reload")
	}

	// 5. Reinstalling clears uninstalled tombstone.
	if _, err := reg2.Install(zipBundle); err != nil {
		t.Fatalf("reinstall readfrog: %v", err)
	}
	if m2, exists := reg2.Manifest("readfrog"); !exists || m2.Version != "1.0.1" {
		t.Fatalf("expected reinstalled v1.0.1 manifest, got exists=%v manifest=%+v", exists, m2)
	}
}
