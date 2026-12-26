package bindings

import "deviceshare/internal/core"

// SetTablet says whether this device is a tablet. Call it before Start.
func SetTablet(on bool) { core.SetTablet(on) }
