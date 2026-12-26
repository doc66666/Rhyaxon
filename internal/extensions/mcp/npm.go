package mcp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

var packageSpec = regexp.MustCompile(`^((?:@[a-z0-9][a-z0-9._-]*/)?[a-z0-9][a-z0-9._-]*)@([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)$`)

func ValidPackage(address string) bool {
	return len(address) <= 240 && packageSpec.MatchString(address)
}

// Install into an empty application-owned prefix. Never pass shell text to
// npm, inherit model credentials, or run lifecycle scripts.
func InstallPackage(ctx context.Context, dir, address string) error {
	if !ValidPackage(address) {
		return ErrConfig
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	args := []string{"install", "--prefix", dir, "--ignore-scripts", "--omit=dev", "--no-audit", "--no-fund", "--save-exact", "--fetch-retries=1", "--", address}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cli := filepath.Join(filepath.Dir(node), "node_modules", "npm", "bin", "npm-cli.js")
		cmd = exec.CommandContext(ctx, node, append([]string{cli}, args...)...)
	} else {
		cmd = exec.CommandContext(ctx, "npm", args...)
	}
	hideCommand(cmd)
	cmd.Dir = dir
	cmd.Env = []string{"npm_config_ignore_scripts=true"}
	for _, k := range []string{"PATH", "SystemRoot", "USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP", "TMPDIR", "PATHEXT", "LANG", "HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "NODE_EXTRA_CA_CERTS"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"private":true}`), 0600) != nil || cmd.Run() != nil {
		return ErrUnavailable
	}
	return nil
}

// Only the installed package's own, unambiguous Node entry point is eligible.
func PackageCommand(dir, address string, args []string) (*Command, error) {
	if !ValidPackage(address) {
		return nil, ErrConfig
	}
	match := packageSpec.FindStringSubmatch(address)
	root := filepath.Join(dir, "node_modules", match[1])
	f, err := os.OpenRoot(root)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer f.Close()
	data, err := f.ReadFile("package.json")
	var info struct {
		Name, Version string
		Bin           json.RawMessage
	}
	if err != nil || json.Unmarshal(data, &info) != nil || info.Name != match[1] || info.Version != match[2] {
		return nil, ErrConfig
	}
	var rel string
	if json.Unmarshal(info.Bin, &rel) != nil {
		var bin map[string]string
		if json.Unmarshal(info.Bin, &bin) != nil {
			return nil, ErrConfig
		}
		rel = bin[filepath.Base(match[1])]
		if len(bin) == 1 {
			for _, v := range bin {
				rel = v
			}
		}
	}
	if !filepath.IsLocal(rel) || strings.ContainsRune(rel, 0) {
		return nil, ErrConfig
	}
	if stat, err := f.Stat(rel); err != nil || !stat.Mode().IsRegular() {
		return nil, ErrConfig
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, ErrUnavailable
	}
	return &Command{Path: node, Dir: dir, Args: append([]string{filepath.Join(root, rel)}, args...)}, nil
}
