package api

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"

	"github.com/InkaNode/kuraka/internal/store"
)

func TestQRImage(t *testing.T) {
	uri, err := qrImage("2@" + strings.Repeat("AbCd1234+/=,", 20))
	if err != nil {
		t.Fatal(err)
	}
	data, ok := strings.CutPrefix(uri, "data:image/png;base64,")
	if !ok {
		t.Fatalf("not a PNG data URI: %.40s", uri)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	size := img.Bounds().Dx()
	if size < 200 || img.Bounds().Dy() != size {
		t.Fatalf("size: %v", img.Bounds())
	}
	// Scanners need the white quiet zone around the code.
	if r, _, _, _ := img.At(0, 0).RGBA(); r != 0xffff {
		t.Fatalf("corner is not white: %x", r)
	}
	if !strings.Contains(csp, "img-src 'self' data:") {
		t.Fatal("the CSP does not allow the QR image")
	}
}

func TestQRFieldsWithoutBridge(t *testing.T) {
	out := map[string]any{}
	(&Server{}).qrFields(out, store.WAChannel{}, true)
	if out["kind"] != "qr" || out["status"] != "logged_out" || out["qr"] != nil || out["qr_image"] != nil {
		t.Fatalf("fields: %v", out)
	}
}
