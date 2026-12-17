package update

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"golang.org/x/mod/semver"
	"regexp"
	"strings"
	"time"
)

const Repository = "Fang5237/sap-mcp"
const Site = "https://fang5237.github.io/sap-mcp/"
const MaxSize = 200 << 20

var stable = regexp.MustCompile("^(0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})[.](0|[1-9][0-9]{0,8})$")

func Newer(a, b string) bool {
	return stable.MatchString(a) && stable.MatchString(b) && semver.Compare("v"+a, "v"+b) > 0
}
func Asset(v string) string {
	return "https://github.com/" + Repository + "/releases/download/v" + v + "/SAP-MCP.exe"
}

type Manifest struct {
	Version   string    `json:"version"`
	URL       string    `json:"url"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	Published time.Time `json:"published"`
	Notes     string    `json:"notes"`
}

func Verify(raw, sig []byte) (m Manifest, err error) {
	key, e := hex.DecodeString(PublicKey)
	if e != nil {
		return m, &Failure{Stage: "verify_manifest", Code: "SIGNATURE_INVALID", Message: "更新清单签名无法验证，已停止安装", cause: e}
	}
	return verify(raw, sig, key)
}
func verify(raw, sig, key []byte) (m Manifest, err error) {
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, raw, sig) {
		return m, &Failure{Stage: "verify_manifest", Code: "SIGNATURE_INVALID", Message: "更新清单签名无效，已停止安装"}
	}
	if err = json.Unmarshal(raw, &m); err != nil {
		return m, &Failure{Stage: "verify_manifest", Code: "MANIFEST_INVALID", Message: "更新清单格式无效，已停止安装", cause: err}
	}
	digest, e := hex.DecodeString(m.SHA256)
	if !stable.MatchString(m.Version) || m.URL != Asset(m.Version) || m.Size < 1 || m.Size > MaxSize || e != nil || len(digest) != 32 || m.Published.IsZero() || m.Published.After(time.Now().Add(24*time.Hour)) || len(m.Notes) > 4096 {
		return Manifest{}, &Failure{Stage: "verify_manifest", Code: "MANIFEST_INVALID", Message: "无效的稳定版清单，已停止安装"}
	}
	m.SHA256 = strings.ToLower(m.SHA256)
	return m, nil
}
