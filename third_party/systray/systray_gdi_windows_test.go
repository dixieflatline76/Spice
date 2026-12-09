//go:build windows

package systray

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/sys/windows"
)

var procGetGuiResources = u32.NewProc("GetGuiResources")

func currentGDIObjects(t *testing.T) uint32 {
	t.Helper()
	hProc, err := windows.GetCurrentProcess()
	if err != nil {
		t.Fatalf("GetCurrentProcess: %v", err)
	}
	const grGDIObjects = 0
	ret, _, _ := procGetGuiResources.Call(uintptr(hProc), grGDIObjects)
	return uint32(ret)
}

func writeMinimalTestICO(t *testing.T) string {
	t.Helper()
	const w, h = 16, 16
	// 6-byte ICONDIR + 16-byte ICONDIRENTRY + 40-byte BITMAPINFOHEADER + 16*16*4 XOR + 16*4 AND
	dibSize := uint32(40 + w*h*4 + h*4)
	buf := make([]byte, 6+16+dibSize)

	// ICONDIR
	binary.LittleEndian.PutUint16(buf[0:2], 0)
	binary.LittleEndian.PutUint16(buf[2:4], 1) // type = ICO
	binary.LittleEndian.PutUint16(buf[4:6], 1) // count = 1

	// ICONDIRENTRY
	buf[6] = w
	buf[7] = h
	binary.LittleEndian.PutUint16(buf[10:12], 1)  // planes
	binary.LittleEndian.PutUint16(buf[12:14], 32) // bpp
	binary.LittleEndian.PutUint32(buf[14:18], dibSize)
	binary.LittleEndian.PutUint32(buf[18:22], 22) // offset

	// BITMAPINFOHEADER (height is doubled for XOR+AND masks in ICO)
	dib := buf[22:]
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], w)
	binary.LittleEndian.PutUint32(dib[8:12], h*2)
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 32)

	// Opaque pixels
	pixels := dib[40 : 40+w*h*4]
	for i := 0; i < len(pixels); i += 4 {
		pixels[i+0] = 0x20
		pixels[i+1] = 0x80
		pixels[i+2] = 0xE0
		pixels[i+3] = 0xFF
	}

	p := filepath.Join(t.TempDir(), "test.ico")
	if err := os.WriteFile(p, buf, 0o600); err != nil {
		t.Fatalf("WriteFile test.ico: %v", err)
	}
	return p
}

func TestResetMenu_DoesNotLeakGDIHBitmaps(t *testing.T) {
	systrayReady = func() {}
	systrayExit = func() {}
	systrayExitCalled = false

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	wt.visibleItems = make(map[uint32][]uint32)
	wt.menus = make(map[uint32]windows.Handle)
	wt.menuOf = make(map[uint32]windows.Handle)
	wt.menuItemIcons = make(map[uint32]windows.Handle)
	wt.loadedImages = make(map[string]windows.Handle)
	if err := wt.createMenu(); err != nil {
		t.Fatalf("createMenu failed: %v", err)
	}
	wt.initialized.Store(true)
	defer func() {
		ResetMenu()
		_, _, _ = pDestroyMenu.Call(uintptr(wt.menus[0]))
		wt.initialized.Store(false)
	}()

	icoBytes, err := os.ReadFile(writeMinimalTestICO(t))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}

	// Warm up one cycle so cached HICON and lazy DLL globals settle.
	warm := AddMenuItem("Warmup", "")
	warm.SetIcon(icoBytes)
	ResetMenu()

	baselineGDI := currentGDIObjects(t)

	const cycles = 100
	const itemsPerCycle = 5
	for c := 0; c < cycles; c++ {
		for i := 0; i < itemsPerCycle; i++ {
			mi := AddMenuItem("Item", "")
			mi.SetIcon(icoBytes)
			// Overwrite icon once to also test SetIconFromFilePath replacement cleanup
			mi.SetIcon(icoBytes)
		}
		ResetMenu()
	}

	afterGDI := currentGDIObjects(t)
	var leaked int64
	if afterGDI > baselineGDI {
		leaked = int64(afterGDI - baselineGDI)
	}
	if leaked > 5 {
		t.Fatalf("GDI HBITMAP handle leak detected across %d ResetMenu cycles: baseline=%d, after=%d (leaked +%d GDI objects)",
			cycles, baselineGDI, afterGDI, leaked)
	}
}
