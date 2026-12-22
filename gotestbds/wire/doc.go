// Package wire decodes join-sequence definitions a real Bedrock client uses
// to draw custom content without ever seeing a behaviour pack.
//
// Sources:
//   - GameData.CustomBlocks ([]protocol.BlockEntry) — network block palette
//   - packet.ItemRegistry / GameData.Items — item component NBT
//   - packet.SyncActorProperty / GameData.PropertyData — entity property defs
//
// Read and write registries only on the bot goroutine.
package wire
