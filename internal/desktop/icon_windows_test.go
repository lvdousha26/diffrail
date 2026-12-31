//go:build amd64 || arm64

package desktop

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"

	"golang.org/x/sys/windows"
)

func TestApplicationIcons(t *testing.T) {
	var instance windows.Handle
	if err := windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &instance); err != nil {
		t.Fatal(err)
	}
	if appIcon(instance) == 0 {
		t.Fatal("Windows could not load the window class icon")
	}
	load := func(id, kind windows.ResourceID) []byte {
		t.Helper()
		res, err := windows.FindResource(instance, id, kind)
		if err != nil {
			t.Fatal(err)
		}
		data, err := windows.LoadResourceData(instance, res)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	group := load(iconResource, windows.RT_GROUP_ICON)
	sizes := []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256}
	// GRPICONDIR has a six-byte header and 14 bytes per icon resource.
	if len(group) != 6+14*len(sizes) || int(binary.LittleEndian.Uint16(group[4:])) != len(sizes) {
		t.Fatalf("unexpected icon directory length %d", len(group))
	}
	for i, size := range sizes {
		entry := group[6+i*14:]
		id := windows.ResourceID(binary.LittleEndian.Uint16(entry[12:]))
		img, err := png.Decode(bytes.NewReader(load(id, windows.RT_ICON)))
		if err != nil {
			t.Fatal(err)
		}
		if entry[0] != byte(size) || entry[1] != byte(size) || img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Errorf("invalid %d px icon in resource %d", size, id)
		}
	}
}
