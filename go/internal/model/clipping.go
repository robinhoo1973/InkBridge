package model

import "github.com/robinhoo1973/InkBridge/go/internal/clippings"

// Clipping is the Kindle My Clippings entry owned by the clippings package.
// The alias keeps existing app call sites source-compatible.
type Clipping = clippings.Clipping
