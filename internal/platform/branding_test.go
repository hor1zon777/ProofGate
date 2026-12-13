package platform

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAppearanceAndPinnedSDK(t *testing.T) {
	a := testApp(t)
	a.Web = fstest.MapFS{"powcaptcha.js": {Data: []byte("window.PowCaptcha={}")}}
	owner := owner(t, a)
	var img bytes.Buffer
	must(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 32, 32))))
	input := appearance{"站点展示", "#3300ee", "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes())}
	parse[appearance](t, request(a, "POST", "/api/sites/"+demoID+"/appearance", input, "", owner))
	got := parse[appearance](t, request(a, "GET", "/v1/appearance/"+demoID, nil, "", nil))
	if got.Brand != input.Brand || got.Color != input.Color || !strings.HasPrefix(got.Logo, "data:image/png;base64,") {
		t.Fatal("wrong logo")
	}
	input.Logo = "https://example.com/file.png"
	if input.check() == nil {
		t.Fatal("remote logo accepted")
	}
	w := request(a, "GET", sdkRoute, nil, "", nil)
	if w.Code != 200 || w.Body.String() != "window.PowCaptcha={}" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("versioned sdk missing")
	}
	if !strings.HasPrefix(a.sdkDescriptor()["integrity"].(string), "sha384-") {
		t.Fatal("missing integrity hash")
	}
}
