package drivers

import (
	"encoding/hex"
	"testing"

	"github.com/heptau/zygos/internal/ble"
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// Every family lands at its own driver, whatever else the advertisement lists.
func TestEachScaleFindsItsDriver(t *testing.T) {
	reg := All()
	cases := map[string]ble.Advertisement{
		"okok": {ManufacturerData: mustHex("c0111e0517700a1125282947af158c")},
		"miscale": {ServiceUUIDs: []string{"181d"}, ServiceData: []ble.ServiceData{
			{UUID: "0000181d-0000-1000-8000-00805f9b34fb", Data: mustHex("229e43e507040b101301")}}},
		"xiaomi":   {ServiceData: []ble.ServiceData{{UUID: "fe95", Data: mustHex("4859044c019a80a275939010f0abc4fadc0600003d29c044")}}},
		"qnscale":  {LocalName: "QN-Scale"},
		"sigscale": {LocalName: "BF600", ServiceUUIDs: []string{"181d", "181b"}},
	}
	for want, a := range cases {
		d, _, ok := reg.Identify(a)
		if !ok || d.ID() != want {
			t.Errorf("%s: got %v %v", want, d, ok)
		}
	}
	if _, _, ok := reg.Identify(ble.Advertisement{ManufacturerData: mustHex("4c0010020300")}); ok {
		t.Error("an iPhone was taken for a scale")
	}
}
