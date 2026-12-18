package platform

import (
	"bytes"
	"crypto/sha512"
	"database/sql"
	"encoding/base64"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"
)

const sdkVersion = "1.4.1"
const sdkRoute = "/sdk/" + sdkVersion + "/proofgate.js"

func (a *App) sdkDescriptor() object {
	out := object{"version": sdkVersion, "path": sdkRoute}
	if a.Web != nil {
		if body, e := fs.ReadFile(a.Web, "proofgate.js"); e == nil {
			sum := sha512.Sum384(body)
			out["integrity"] = "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
		}
	}
	return out
}

type appearance struct {
	Mode  string `json:"mode"`
	Size  string `json:"size"`
	Brand string `json:"brand"`
	Color string `json:"color"`
	Logo  string `json:"logo"`
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func validInteractionMode(mode string) bool {
	switch mode {
	case "click", "auto", "managed", "invisible":
		return true
	default:
		return false
	}
}

func (v *appearance) check() error {
	if v.Mode == "" {
		v.Mode = "click"
	}
	if !validInteractionMode(v.Mode) {
		return invalid("交互模式仅支持点击、自动、托管或无感")
	}
	if v.Size == "" {
		v.Size = "normal"
	}
	if v.Size != "normal" && v.Size != "compact" {
		return invalid("组件尺寸仅支持标准型或紧凑型")
	}
	v.Brand = strings.TrimSpace(v.Brand)
	if !hexColor.MatchString(v.Color) || utf8.RuneCountInString(v.Brand) > 18 || strings.ContainsAny(v.Brand, "\r\n\t") {
		return invalid("品牌名最多 18 个字符，主题色使用六位十六进制色值")
	}
	if v.Logo == "" {
		return nil
	}
	mime, data, ok := strings.Cut(v.Logo, ",")
	if !ok || mime != "data:image/png;base64" && mime != "data:image/jpeg;base64" {
		return invalid("仅支持 PNG 或 JPEG 图片")
	}
	raw, e := base64.StdEncoding.DecodeString(data)
	if e != nil || len(raw) > 300<<10 {
		return invalid("图片太大或格式不正确")
	}
	cfg, _, e := image.DecodeConfig(bytes.NewReader(raw))
	if e != nil || cfg.Width > 256 || cfg.Height > 256 || cfg.Width < 1 || cfg.Height < 1 {
		return invalid("请使用不超过 256 × 256 像素的图标")
	}
	img, _, e := image.Decode(bytes.NewReader(raw))
	if e != nil {
		return invalid("无法读取图标")
	}
	var buf bytes.Buffer
	if e = png.Encode(&buf, img); e != nil {
		return e
	}
	v.Logo = "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	return nil
}
func (a *App) branding(id string) (appearance, error) {
	raw, e := a.db.meta("brand/" + id)
	if errors.Is(e, sql.ErrNoRows) {
		return appearance{Mode: "click", Color: "#345bf1", Size: "normal"}, nil
	}
	if e != nil {
		return appearance{}, e
	}
	v, err := jsonValue[appearance](raw)
	if !validInteractionMode(v.Mode) {
		v.Mode = "click"
	}
	if v.Size == "" {
		v.Size = "normal"
	}
	return v, err
}
func (a *App) publicBrand(w http.ResponseWriter, r *http.Request) (any, error) {
	id := r.PathValue("id")
	s, e := loadSite(a.db.read, id)
	if e != nil || !s.Active || id == demoID && !a.Demo {
		return nil, notFound
	}
	return a.branding(id)
}
func (a *App) editBrand(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.owner() {
		return nil, denied
	}
	if _, e := loadSite(a.db.read, id); e != nil {
		return nil, e
	}
	if r.Method == "GET" {
		return a.branding(id)
	}
	var v appearance
	if e := decode(r, &v); e != nil {
		return nil, e
	}
	if e := v.check(); e != nil {
		return nil, e
	}
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		if _, e := t.Exec("INSERT INTO meta VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", "brand/"+id, asJSON(v)); e != nil {
			return e
		}
		return a.audit(t, p.Name, id, "site.brand", object{"mode": v.Mode, "brand": v.Brand, "color": v.Color, "hasLogo": v.Logo != "", "size": v.Size})
	})
	return v, e
}
