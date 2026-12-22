package wire_test

import (
	"testing"

	"github.com/smell-of-curry/go-test-bds/gotestbds/wire"
	"github.com/smell-of-curry/go-test-bds/gotestbds/wire/testdata"
)

func TestPaletteResolvesGeometryWithoutBehaviourPack(t *testing.T) {
	reg := wire.NewRegistries()
	reg.LoadGameData(testdata.JoinGameData())

	def, ok := reg.Block(testdata.CustomCrateName)
	if !ok {
		t.Fatalf("palette missing %s", testdata.CustomCrateName)
	}
	if def.MolangVersion != 10 {
		t.Fatalf("molangVersion=%d want 10", def.MolangVersion)
	}
	if def.Components.Geometry != testdata.CustomCrateGeometry {
		t.Fatalf("geometry=%q want %q", def.Components.Geometry, testdata.CustomCrateGeometry)
	}
	mat, ok := def.Components.MaterialInstances["*"]
	if !ok {
		t.Fatal("missing * material instance")
	}
	if mat.Texture != testdata.CustomCrateTexture {
		t.Fatalf("texture=%q want %q", mat.Texture, testdata.CustomCrateTexture)
	}
	if mat.RenderMethod != "opaque" || !mat.FaceDimming || !mat.AmbientOcclusion {
		t.Fatalf("material flags unexpected: %+v", mat)
	}
	if def.Components.Transformation == nil || def.Components.Transformation.RY != 90 {
		t.Fatalf("transformation=%+v", def.Components.Transformation)
	}
	if def.Components.LightEmission == nil || *def.Components.LightEmission != 0.4 {
		t.Fatalf("lightEmission=%v", def.Components.LightEmission)
	}
	if len(def.Properties) != 1 || def.Properties[0].Name != "fixture:open" {
		t.Fatalf("properties=%+v", def.Properties)
	}
	if len(def.Permutations) != 1 || def.Permutations[0].Components.Geometry == "" {
		t.Fatalf("permutations=%+v", def.Permutations)
	}
}

func TestItemRegistryAndActorProperties(t *testing.T) {
	reg := wire.NewRegistries()
	reg.ApplyItemRegistry(testdata.ItemRegistryPacket())
	item, ok := reg.Item("fixture:custom_widget")
	if !ok || !item.ComponentBased {
		t.Fatalf("item=%+v ok=%v", item, ok)
	}
	if item.Icon != "fixture_custom_widget" {
		t.Fatalf("icon=%q", item.Icon)
	}
	if _, ok := reg.Item("minecraft:stick"); ok {
		t.Fatal("vanilla name-only item must not be stored")
	}

	reg.ApplySyncActorProperty(testdata.SyncActorPropertyPacket())
	actor, ok := reg.ActorProps("minecraft:armadillo")
	if !ok {
		t.Fatal("missing armadillo props")
	}
	if len(actor.Properties) != 1 {
		t.Fatalf("props=%+v", actor.Properties)
	}
	p := actor.Properties[0]
	if p.Name != "minecraft:armadillo_state" || p.Type != "enum" || p.TypeID != wire.ActorPropEnum {
		t.Fatalf("prop=%+v", p)
	}
	if len(p.Enum) != 5 || p.Default != "unrolled" {
		t.Fatalf("enum/default=%+v", p)
	}
}
