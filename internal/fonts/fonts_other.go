//go:build nogui || (!darwin && !windows && !linux) || (darwin && !cgo)

package fonts

import "errors"

const Available = false

func installed() ([]Face, error) {
	return nil, errors.New("installed fonts are available only in the desktop app")
}
