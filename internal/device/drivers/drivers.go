// Package drivers assembles the registry of every supported scale driver,
// shared by the app, the CLI (sniff) and the dev server.
package drivers

import (
	"github.com/heptau/zygos/internal/device"
	"github.com/heptau/zygos/internal/device/beurerold"
	"github.com/heptau/zygos/internal/device/miscale"
	"github.com/heptau/zygos/internal/device/okok"
	"github.com/heptau/zygos/internal/device/qnscale"
	"github.com/heptau/zygos/internal/device/sigscale"
	"github.com/heptau/zygos/internal/device/xiaomi"
)

// All returns a registry of all drivers. The order matters: the broadcast
// drivers come first and sigscale (anything that advertises the standard
// weight services) last. Each call makes new driver state (xiaomi pairs the
// two packets of an S400 weighing), so call it once per process.
func All() *device.Registry {
	return device.NewRegistry(okok.Driver{}, miscale.Driver{}, xiaomi.New(), qnscale.Driver{}, beurerold.Driver{}, sigscale.Driver{})
}
