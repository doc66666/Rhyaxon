package rhyax

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

func outputKey(p string) string {
	p = filepath.Clean(p)
	if os.PathSeparator == '\\' {
		p = strings.ToLower(p)
	}
	return p
}

// Reserve declared destinations across both file tools and scripts. No lock
// is held across process execution, so unrelated tasks can run concurrently.
func (e *Engine) claimOutputs(j *job, paths []string) (func(), error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.externalWriters == nil {
		e.externalWriters = map[string]*job{}
	}
	for _, p := range paths {
		if other := e.externalWriters[outputKey(p)]; other != nil && other != j {
			return nil, fmt.Errorf("另一项任务正在写入 %s，请重新读取后再试", p)
		}
	}
	for _, p := range paths {
		e.externalWriters[outputKey(p)] = j
	}
	return func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		for _, p := range paths {
			delete(e.externalWriters, outputKey(p))
		}
	}, nil
}

type outputStamp struct {
	info     os.FileInfo
	required bool
}

type outputWatch map[string]outputStamp

// Also recognize an exact user-named destination when the script omitted
// outputs. Never enumerate the user's directory or publish unrelated changes.
var pathLiteral = regexp.MustCompile(`(?:[A-Za-z]:[\\/]|/)[^"'<>` + "\x60" + `|\r\n，。；？！、]+`)
var fileLiteral = regexp.MustCompile(`[\p{L}\p{N}_.~-]+\.[\p{L}\p{N}]+`)

func watchOutputs(goal, command string, outputs []string) ([]string, outputWatch) {
	var relative []string
	watch := outputWatch{}
	add := func(p string, required bool) {
		p = filepath.Clean(p)
		if _, ok := watch[p]; ok {
			return
		}
		info, _ := os.Lstat(p)
		watch[p] = outputStamp{info, required}
	}
	for _, p := range outputs {
		if filepath.IsAbs(p) {
			add(p, true)
		} else {
			relative = append(relative, filepath.ToSlash(p))
		}
	}
	for _, raw := range pathLiteral.FindAllString(goal, -1) {
		path := strings.TrimSpace(raw)
		if !filepath.IsAbs(path) || strings.HasPrefix(filepath.ToSlash(path), "//") {
			continue
		}
		info, err := os.Lstat(path)
		if err == nil && info.IsDir() {
			for _, name := range fileLiteral.FindAllString(goal, -1) {
				if strings.Contains(command, name) {
					add(filepath.Join(path, name), false)
				}
			}
		} else if filepath.Ext(path) != "" && strings.Contains(command, filepath.Base(path)) {
			add(path, false)
		}
	}
	return relative, watch
}

func (j *job) publication(path string, err error) {
	key := filepath.ToSlash(path)
	if err == nil {
		delete(j.unpublished, key)
		return
	}
	if j.unpublished == nil {
		j.unpublished = map[string]string{}
	}
	j.unpublished[key] = err.Error()
}

// Only a real file read back through the same workspace binding as preview
// can produce a delivery record. A command string is never a receipt.
func (e *Engine) verifyExternal(j *job, watch outputWatch) (map[string]string, error) {
	verified := map[string]string{}
	var missing []string
	for path, before := range watch {
		after, err := os.Lstat(path)
		if err == nil && after.Mode().IsRegular() && (before.info == nil ||
			!os.SameFile(before.info, after) || before.info.Size() != after.Size() || !before.info.ModTime().Equal(after.ModTime())) {
			data, readErr := e.source(j, path)
			if readErr == nil {
				hash := sha256.Sum256(data)
				verified[path] = hex.EncodeToString(hash[:])
				j.publication(path, nil)
				continue
			}
			err = readErr
		}
		if before.required {
			if err == nil {
				err = fmt.Errorf("目标未更新或不是普通文件")
			}
			missing = append(missing, path+" · "+err.Error())
			j.publication(path, err)
		}
	}
	if len(missing) > 0 {
		return verified, fmt.Errorf("未能核实交付，请更正后再试。%s", strings.Join(missing, "，"))
	}
	return verified, nil
}
