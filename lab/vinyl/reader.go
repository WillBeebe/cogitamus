// Package vinyl decodes laterally modulated groove images in presentation order.
package vinyl

// Each rectified frame holds two overlapping blocks in playback order.
const (
	Rate     = 16000
	Block    = 320
	Width    = 2 * Block
	Height   = 80
	HalfTurn = 45 // 900 ms at 33⅓ rpm
)

//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package vinyl -func Accept -route /accept accept.fari > accept_gen.go.tmp && mv accept_gen.go.tmp accept_gen.go"
