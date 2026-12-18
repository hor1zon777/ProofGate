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
	a.Web = fstest.MapFS{"proofgate.js": {Data: []byte("window.ProofGate={}")}}
	owner := owner(t, a)
	var img bytes.Buffer
	must(t, png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 32, 32))))
	if v, e := a.branding(demoID); e != nil || v.Size != "normal" || v.Mode != "click" {
		t.Fatal("default appearance")
	}
	input := appearance{Mode: "invisible", Size: "compact", Brand: "站点展示", Color: "#3300ee", Logo: "data:image/png;base64," + base64.StdEncoding.EncodeToString(img.Bytes())}
	parse[appearance](t, request(a, "POST", "/api/sites/"+demoID+"/appearance", input, "", owner))
	got := parse[appearance](t, request(a, "GET", "/v1/appearance/"+demoID, nil, "", nil))
	if got.Mode != "invisible" || got.Size != "compact" || got.Brand != input.Brand || got.Color != input.Color || !strings.HasPrefix(got.Logo, "data:image/png;base64,") {
		t.Fatal("wrong appearance")
	}
	for _, valid := range []string{"click", "auto", "managed", "invisible"} {
		input.Mode = valid
		if input.check() != nil {
			t.Fatalf("valid mode rejected: %s", valid)
		}
	}
	for _, bad := range []string{"button", "interactive", "other"} {
		input.Mode = bad
		if input.check() == nil {
			t.Fatalf("invalid mode accepted: %s", bad)
		}
	}
	input.Mode = "managed"
	input.Size = "other"
	if input.check() == nil {
		t.Fatal("invalid size accepted")
	}
	input.Size = "normal"
	input.Logo = "https://example.com/file.png"
	if input.check() == nil {
		t.Fatal("remote logo accepted")
	}
	w := request(a, "GET", sdkRoute, nil, "", nil)
	if w.Code != 200 || w.Body.String() != "window.ProofGate={}" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Fatal("versioned sdk missing")
	}
	if !strings.HasPrefix(a.sdkDescriptor()["integrity"].(string), "sha384-") {
		t.Fatal("missing integrity hash")
	}
}
