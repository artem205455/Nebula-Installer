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

func TestClientReleaseAssetAllowlist(t *testing.T) {
	client := Component{Name: "client", ManifestName: "client-manifest.json"}
	launcher := Component{Name: "launcher", ManifestName: "launcher-manifest.json"}
	tests := []struct {
		component Component
		name      string
		kind      string
		ok        bool
	}{
		{component: client, name: "client-manifest.json", kind: kindManifest, ok: true},
		// 1.8.9.jar is the Nebula Client's own file name: the launcher
		// installs it as .nebula/client/1.8.9.jar, and the server streams it.
		{component: client, name: clientJarName, kind: kindPackage, ok: true},
		{component: client, name: "nebula-client-1.0.0.jar", kind: kindPackage, ok: true},
		{component: client, name: "nebula-client-1.0.0.zip", kind: kindPackage, ok: true},
		{component: client, name: "1.8.9.jar.sha256", ok: false},
		{component: client, name: "client-manifest.json.bak", ok: false},
		{component: client, name: "../1.8.9.jar", ok: false},
		// A launcher ZIP is still a zip: the jar name belongs to the client,
		// because an application is not a jar.
		{component: launcher, name: clientJarName, ok: false},
		{component: launcher, name: "nebula-launcher-1.0.0.jar", ok: false},
		{component: launcher, name: "nebula-launcher-1.0.0.zip", kind: kindPackage, ok: true},
		{component: launcher, name: "launcher-manifest.json", kind: kindManifest, ok: true},
		// The installer publishes two fixed files and no jar at all.
		{component: Component{Name: "installer"}, name: clientJarName, ok: false},
		{component: Component{Name: "installer"}, name: "NebulaInstaller.exe", kind: kindPackage,
			ok: true},
	}
	for _, tt := range tests {
		t.Run(tt.component.Name+"/"+tt.name, func(t *testing.T) {
			kind, ok := allowedAsset(tt.component, tt.name)
			if ok != tt.ok || kind != tt.kind {
				t.Fatalf("allowedAsset(%s, %q) = (%q, %v), want (%q, %v)",
					tt.component.Name, tt.name, kind, ok, tt.kind, tt.ok)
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


// A client release carries three assets — the signed manifest, the ZIP and the
// jar — and the server must stream each of them. The launcher's manifest is a
// zip and a manifest, and its jar name is refused, so the two components never
// serve each other's files.
func TestClientReleaseCarriesThreeAssets(t *testing.T) {
	client := Component{Name: "client", ManifestName: "client-manifest.json"}
	launcher := Component{Name: "launcher", ManifestName: "launcher-manifest.json"}
	tests := []struct {
		component Component
		name      string
		kind      string
		ok        bool
	}{
		{component: client, name: "client-manifest.json", kind: kindManifest, ok: true},
		{component: client, name: "nebula-client-1.0.0.zip", kind: kindPackage, ok: true},
		{component: client, name: clientJarName, kind: kindPackage, ok: true},
		// The launcher publishes a zip and a manifest: an application is not a
		// jar, so its own jar name and the client's are both refused.
		{component: launcher, name: "launcher-manifest.json", kind: kindManifest, ok: true},
		{component: launcher, name: "nebula-launcher-1.0.0.zip", kind: kindPackage, ok: true},
		{component: launcher, name: "nebula-launcher-1.0.0.jar", ok: false},
		{component: launcher, name: clientJarName, ok: false},
		// The client does not publish a launcher package under its own prefix.
		{component: client, name: "nebula-launcher-1.0.0.zip", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.component.Name+"/"+tt.name, func(t *testing.T) {
			kind, ok := allowedAsset(tt.component, tt.name)
			if ok != tt.ok || kind != tt.kind {
				t.Fatalf("allowedAsset(%s, %q) = (%q, %v), want (%q, %v)",
					tt.component.Name, tt.name, kind, ok, tt.kind, tt.ok)
			}
		})
	}
}
