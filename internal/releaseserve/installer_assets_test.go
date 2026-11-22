package releaseserve

import "testing"

func TestInstallerReleaseAssetAllowlist(t *testing.T) {
	installer := Component{Name: "installer"}
	tests := []struct {
		name string
		kind string
		ok   bool
	}{
		{name: "NebulaInstaller.exe", kind: kindPackage, ok: true},
		{name: "NebulaInstaller.exe.sha256", kind: kindPackage, ok: true},
		{name: "other.exe", ok: false},
		{name: "launcher-manifest.json", ok: false},
		{name: "../NebulaInstaller.exe", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kind, ok := allowedAsset(installer, tt.name)
			if ok != tt.ok || kind != tt.kind {
				t.Fatalf("allowedAsset(%q) = (%q, %v), want (%q, %v)", tt.name, kind, ok, tt.kind, tt.ok)
			}
		})
	}
}

func TestInstallerContentTypes(t *testing.T) {
	tests := map[string]string{
		"NebulaInstaller.exe": "application/vnd.microsoft.portable-executable",
		"NebulaInstaller.exe.sha256": "text/plain; charset=utf-8",
		"nebula-launcher-1.0.0.zip": "application/zip",
	}
	for name, want := range tests {
		if got := assetContentType(name); got != want {
			t.Errorf("assetContentType(%q) = %q, want %q", name, got, want)
		}
	}
}
