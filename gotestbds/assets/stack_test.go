package assets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStackServerPackWins(t *testing.T) {
	vanilla := filepath.Join("testdata", "vanilla")
	server := filepath.Join("testdata", "server")
	st, err := BuildStack([]StackEntry{
		{ID: PackIDVanilla, Dir: vanilla},
		{ID: "22222222-2222-2222-2222-222222222222", UUID: "22222222-2222-2222-2222-222222222222", Version: "1.2.3", Dir: server},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}

	if got := st.Winner("textures/blocks/stone.png"); got != "22222222-2222-2222-2222-222222222222" {
		t.Fatalf("winner=%q, want server pack (later in ResourcePackStack apply order)", got)
	}
	_, data, _, err := st.Resolve("textures/blocks/stone.png")
	if err != nil {
		t.Fatal(err)
	}
	// Device tier 5 selects subpack "full" (memory_performance_tier 5), which
	// overrides the server pack root — evidence for the subpack rule.
	if string(data) != "server-stone-full" {
		t.Fatalf("stone bytes=%q, want server-stone-full (server pack + full subpack)", data)
	}

	if got := st.Winner("textures/blocks/dirt.png"); got != PackIDVanilla {
		t.Fatalf("dirt winner=%q, want vanilla (only baseline defines it)", got)
	}
}

// PokeBedrock's split res sends 3d before core; the 3d entity files must win
// or every Pokémon renders as core's 2D substitute.
func TestApplyOrderWireIndexZeroWins(t *testing.T) {
	top := StackEntry{ID: "top", Dir: filepath.Join("testdata", "server")}
	below := StackEntry{ID: "below", Dir: filepath.Join("testdata", "vanilla")}
	entries := append([]StackEntry{{ID: PackIDVanilla, Dir: filepath.Join("testdata", "vanilla")}}, applyOrder([]StackEntry{top, below})...)
	st, err := BuildStack(entries, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Winner("textures/blocks/stone.png"); got != "top" {
		t.Fatalf("winner=%q, want wire index 0", got)
	}
}

func TestSubpackMemoryPerformanceTier(t *testing.T) {
	server := filepath.Join("testdata", "server")
	st, err := BuildStack([]StackEntry{{ID: "srv", Dir: server}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, data, _, err := st.Resolve("textures/blocks/stone.png")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "server-stone-lite" {
		t.Fatalf("tier1 stone=%q, want server-stone-lite", data)
	}
}

// Flat sprite URLs must resolve from the pack ROOT — some packs keep 2D
// sprites outside subpacks/3d.
func TestFlatSpritePathsResolveFromPackRoot(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("manifest.json", `{"format_version":2,"header":{"name":"t","uuid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","version":[1,0,0]},"modules":[{"type":"resources","uuid":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","version":[1,0,0]}]}`)
	write("textures/sprites/default/critter.png", "SPRITE")
	write("textures/ui/icons/badge.png", "BALL")
	// A 3D subpack must not be required for flat art.
	write("subpacks/3d/textures/sprites/default/critter.png", "WRONG")

	st, err := BuildStack([]StackEntry{{ID: "pb", Dir: dir}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"textures/sprites/default/critter.png",
		"textures/ui/icons/badge.png",
	} {
		_, data, _, err := st.Resolve(path)
		if err != nil {
			t.Fatalf("Resolve(%s): %v", path, err)
		}
		want := "SPRITE"
		if strings.Contains(path, "icons") {
			want = "BALL"
		}
		if string(data) != want {
			t.Fatalf("Resolve(%s)=%q, want %q (pack root, not subpacks/3d)", path, data, want)
		}
	}
}

func TestNormalizePathTraversal(t *testing.T) {
	for _, p := range []string{"../secret", "..\\secret", "/etc/passwd", "a/../../b", ""} {
		if _, err := NormalizePath(p); err == nil {
			t.Fatalf("NormalizePath(%q) succeeded, want error", p)
		}
	}
	got, err := NormalizePath(`Textures\Blocks\Stone.PNG`)
	if err != nil {
		t.Fatal(err)
	}
	if got != "textures/blocks/stone.png" {
		t.Fatalf("got %q", got)
	}
}

// Per-layer UI inventory is not the winning-path index: a lower-priority
// definition still contributes to the resolver and selected subpack paths
// must be exposed relative to the active pack, not the physical directory.
func TestPackInfoListsEveryActiveUILayer(t *testing.T) {
	writePack := func(dir string, paths []string) {
		t.Helper()
		manifest := `{"format_version":2,"header":{"name":"t","uuid":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","version":[1,0,0]},"modules":[{"type":"resources","uuid":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","version":[1,0,0]}],"subpacks":[{"folder_name":"full","name":"Full","memory_performance_tier":5},{"folder_name":"low","name":"Low","memory_performance_tier":1}]}`
		write := func(rel, body string) {
			target := filepath.Join(dir, rel)
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		write("manifest.json", manifest)
		for _, path := range paths {
			write(path, "{}")
		}
	}
	base := t.TempDir()
	top := t.TempDir()
	empty := t.TempDir()
	writePack(base, []string{"ui/_ui_defs.json", "ui/shared.json", "textures/ui/ignored.png", "blocks.json", "texts/en_US.lang"})
	writePack(top, []string{"ui/shared.json", "subpacks/full/ui/extra.json", "subpacks/low/ui/excluded.json", "subpacks/full/blocks.json", "subpacks/full/textures/terrain_texture.json", "subpacks/low/texts/en_US.lang"})
	writePack(empty, []string{"textures/ui/icon.png"})
	stack, err := BuildStack([]StackEntry{
		{ID: "base", Dir: base},
		{ID: "top", Dir: top},
		{ID: "empty", Dir: empty},
	}, 5)
	if err != nil {
		t.Fatal(err)
	}
	packs := stack.Packs()
	if got := strings.Join(packs[0].UIFiles, ","); got != "ui/_ui_defs.json,ui/shared.json" {
		t.Fatalf("base inventory = %q", got)
	}
	if got := strings.Join(packs[1].UIFiles, ","); got != "ui/extra.json,ui/shared.json" {
		t.Fatalf("top inventory = %q", got)
	}
	if packs[2].UIFiles == nil || len(packs[2].UIFiles) != 0 {
		t.Fatalf("texture-only inventory must be an explicit empty array, got %#v", packs[2].UIFiles)
	}
	// Both layers retain blocks.json even though only the top layer wins the
	// merged index; the inactive language file is absent on the active layer.
	for _, check := range []struct {
		layer int
		path  string
		want  bool
	}{
		{0, "blocks.json", true},
		{0, "texts/en_us.lang", true},
		{0, "textures/terrain_texture.json", false},
		{1, "blocks.json", true},
		{1, "textures/terrain_texture.json", true},
		{1, "texts/en_us.lang", false},
		{2, "blocks.json", false},
		{2, "textures/flipbook_textures.json", false},
	} {
		got, present := packs[check.layer].LayerFiles[check.path]
		if !present || got != check.want {
			t.Fatalf("layer %d path %q presence=%v value=%v, want explicit %v", check.layer, check.path, present, got, check.want)
		}
	}
	if got := stack.Winner("ui/shared.json"); got != "top" {
		t.Fatalf("winner = %q", got)
	}
}
