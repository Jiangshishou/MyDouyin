package app

import (
	_ "embed"
)

// readfrog_logo.png is the official Read Frog icon (256x256 RGBA PNG) from
// mengxi-ream/read-frog.
//
//go:embed readfrog_logo.png
var readfrogLogoPNG []byte

// readFrogLogo is the official full-color Read Frog icon rendered in the
// Settings sidebar and video player HUD buttons.
var readFrogLogo = mustDecodeBitmap(readfrogLogoPNG)
