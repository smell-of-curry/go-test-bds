package bot

import (
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

// AnimateHandler handles Animate packets (arm swings from other entities).
type AnimateHandler struct{}

// Handle records swing events for tracked entities.
func (*AnimateHandler) Handle(p packet.Packet, b *Bot, a *actor.Actor) error {
	animate := p.(*packet.Animate)
	if animate.ActionType != packet.AnimateActionSwingArm {
		return nil
	}
	ent, ok := a.World().Entity(animate.EntityRuntimeID)
	if !ok {
		return nil
	}
	ent.State().NoteSwing()
	return nil
}
