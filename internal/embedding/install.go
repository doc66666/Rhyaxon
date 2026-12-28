package embedding

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const release = "https://github.com/ggml-org/llama.cpp/releases/download/b13364/"
const weights = "https://huggingface.co/Qwen/Qwen3-Embedding-0.6B-GGUF/resolve/370f27d7550e0def9b39c1f16d3fbaa13aa67728/" + modelName

type asset struct {
	url, digest string
	size        int64
}
type bundle struct {
	server, libs                asset
	serverSHA, cudaSHA, implSHA string
	dependencies                []string
}

var packages = map[string]bundle{
	"windows": {
		asset{release + "llama-b13364-bin-win-cuda-12.4-x64.zip", "a569293be80e9e964d6b1c4f9d50746307f507a11c36d89424864f3575444f4c", 389543077},
		asset{release + "cudart-llama-bin-win-cuda-12.4-x64.zip", "8c79a9b226de4b3cacfd1f83d24f962d0773be79f1e7b75c6af4ded7e32ae1d6", 391443627},
		"f65cf0d15f7b436444f267dca588704ec2fafd3ccf41f935a82f6eceb19f3ce2", "9d0d1394325780d0a728b589447ea49276cae2bf8c11e7da2145b4174907f812", "54cced514eef4a5ff8ae97e930475321f43088ddfffc8baee28419639a35a923",
		[]string{"cudart64_12.dll", "cublas64_12.dll", "cublasLt64_12.dll"},
	},
	"linux": {
		asset{release + "llama-b13364-bin-ubuntu-cuda-12.8-x64.tar.gz", "c4691e904ce304c1b798e908a3e663f10bd47ca754ddb1071551cd68bc682ea6", 242655527},
		asset{release + "cudart-llama-b13364-bin-ubuntu-cuda-12.8-x64.tar.gz", "bd9add56612271545e161648b4f54b428173445325f77765346efe0367e9a580", 594373573},
		"5c15868e0a08e663cb85dc2e3b113731ade79f00baf606fd773f11f6800df659", "66b124ac02b624faf7890b25c7dba70783aa25676f896b1531c98b438fdc8291", "9a69ca3644373ba96b48204056a6361076e36732e7002dac2410b3639f346381",
		[]string{"libcudart.so.12", "libcublas.so.12", "libcublasLt.so.12"},
	},
}

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func verify(ctx context.Context, name, expected string) error {
	f, err := os.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, cancelReader{ctx, f}); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != expected {
		return ErrInvalid
	}
	return nil
}

func checkBackend(ctx context.Context, dir, platform string) error {
	p := packages[platform]
	names := []string{"llama-server", "libggml-cuda.so", "libllama-server-impl.so"}
	if platform == "windows" {
		names = []string{"llama-server.exe", "ggml-cuda.dll", "llama-server-impl.dll"}
	}
	for i, sum := range []string{p.serverSHA, p.cudaSHA, p.implSHA} {
		if err := verify(ctx, filepath.Join(dir, names[i]), sum); err != nil {
			return fmt.Errorf("CUDA 后端 %s 缺失或校验失败，请检查安装", names[i])
		}
	}
	return nil
}

func checkFiles(ctx context.Context, c GPUConfig) error {
	if st, err := os.Stat(c.Model); err != nil || !st.Mode().IsRegular() || st.Size() != 639150592 {
		return errors.New("向量模型缺失或大小不匹配，请先准备编码环境")
	}
	if os.Getenv("RHYAX_EMBED_SERVER") == "" {
		if err := checkBackend(ctx, filepath.Dir(c.Server), runtime.GOOS); err != nil {
			return err
		}
	} else if st, err := os.Stat(c.Server); err != nil || !st.Mode().IsRegular() {
		return errors.New("自定义编码器路径不可用")
	}
	if err := verify(ctx, c.Model, ModelSHA); err != nil {
		return errors.New("向量模型缺失或校验失败，请检查安装")
	}
	return nil
}

// These are the only downloads. A station request cannot choose a URL,
// executable, hash or destination. Verification always precedes extraction.
func openAsset(ctx context.Context, a asset) (io.ReadCloser, error) {
	if root := os.Getenv("RHYAX_EMBED_PACKAGES"); root != "" {
		if !filepath.IsAbs(root) {
			return nil, errors.New("离线安装目录需要使用绝对路径")
		}
		f, err := os.Open(filepath.Join(root, path.Base(a.url)))
		if err != nil {
			return nil, fmt.Errorf("离线安装目录缺少 %s", path.Base(a.url))
		}
		return f, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 8 || req.URL.Scheme != "https" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("下载失败，请检查网络连接")
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, fmt.Errorf("下载失败 HTTP %d", res.StatusCode)
	}
	return res.Body, nil
}

func download(ctx context.Context, a asset, dir string, progress func(string)) (string, error) {
	body, err := openAsset(ctx, a)
	if err != nil {
		return "", err
	}
	defer body.Close()
	f, err := os.CreateTemp(dir, ".embedding-*")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	h := sha256.New()
	src := io.LimitReader(cancelReader{ctx, body}, a.size+1)
	dest := io.MultiWriter(f, h)
	var n int64
	for n < a.size {
		moved, err := io.CopyN(dest, src, min(4<<20, a.size-n))
		if err != nil {
			return "", errors.New("安装文件读取中断或磁盘空间不足")
		}
		n += moved
		progress(fmt.Sprintf("%d%%", 100*n/a.size))
	}
	if n, err := io.Copy(io.Discard, src); err != nil || n != 0 || hex.EncodeToString(h.Sum(nil)) != a.digest {
		return "", errors.New("安装文件校验失败，未安装")
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	ok = true
	return f.Name(), nil
}

// Releases are flat ZIPs or a single top-level directory in tar.gz.
// Resolve Linux SONAME aliases as internal hard links after all files exist.
func unpack(ctx context.Context, file, dir string, zipped bool) error {
	clean := func(name string) bool {
		return filepath.IsLocal(name) && name == path.Base(name) && !strings.ContainsAny(name, ":\\") && name != "."
	}
	write := func(name string, size int64, src io.Reader) error {
		if !clean(name) || size < 0 || size > 1<<30 {
			return ErrInvalid
		}
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
		if err != nil {
			return err
		}
		_, err = io.CopyN(f, cancelReader{ctx, src}, size)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	if zipped {
		z, err := zip.OpenReader(file)
		if err != nil {
			return err
		}
		defer z.Close()
		for _, f := range z.File {
			if !f.Mode().IsRegular() {
				return ErrInvalid
			}
			r, err := f.Open()
			if err != nil {
				return err
			}
			err = write(f.Name, int64(f.UncompressedSize64), r)
			r.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	links := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		prefix, name, ok := strings.Cut(h.Name, "/")
		if !ok || !clean(prefix) || !clean(name) {
			return ErrInvalid
		}
		switch h.Typeflag {
		case tar.TypeReg:
			if err = write(name, h.Size, tr); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if !clean(h.Linkname) {
				return ErrInvalid
			}
			links[name] = h.Linkname
		default:
			return ErrInvalid
		}
	}
	for name, target := range links {
		for n := 0; links[target] != ""; n++ {
			if n >= len(links) {
				return ErrInvalid
			}
			target = links[target]
		}
		if err = os.Link(filepath.Join(dir, target), filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func hasDeps(dir string, platform string) bool {
	for _, name := range packages[platform].dependencies {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && st.Mode().IsRegular() {
			continue
		}
		if platform == "windows" && runtime.GOOS == "windows" {
			if _, err := exec.LookPath(name); err == nil {
				continue
			}
		}
		return false
	}
	return true
}

func installPackage(ctx context.Context, a asset, dest string, check func(string) error, progress func(string)) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); err == nil {
		return check(dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	temp, err := os.MkdirTemp(filepath.Dir(dest), ".cuda-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	archive, err := download(ctx, a, filepath.Dir(dest), progress)
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	progress("解压校验中")
	if err = unpack(ctx, archive, temp, strings.HasSuffix(a.url, ".zip")); err != nil {
		return err
	}
	if err = check(temp); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(temp, dest)
}

func Setup(ctx context.Context, progress func(string)) error {
	if !Supported() {
		return errors.New("此平台仅支持调用远端 GPU")
	}
	if _, err := Devices(ctx); err != nil {
		return err
	}
	cfg := DefaultGPU()
	if !filepath.IsAbs(cfg.Model) || !filepath.IsAbs(cfg.Server) {
		return ErrInvalid
	}
	p := packages[runtime.GOOS]
	report := func(what string) func(string) { return func(s string) { progress(what + " " + s) } }
	if os.Getenv("RHYAX_EMBED_SERVER") == "" {
		dir := filepath.Dir(cfg.Server)
		progress("检查 CUDA 后端")
		if err := installPackage(ctx, p.server, dir, func(root string) error { return checkBackend(ctx, root, runtime.GOOS) }, report("CUDA 后端")); err != nil {
			return err
		}
		if !hasDeps(dir, runtime.GOOS) {
			if err := installPackage(ctx, p.libs, dir+"-libs", func(root string) error {
				if !hasDeps(root, runtime.GOOS) {
					return errors.New("CUDA 运行库不完整")
				}
				return nil
			}, report("CUDA 运行库")); err != nil {
				return err
			}
		}
	}
	progress("检查模型文件")
	if _, err := os.Lstat(cfg.Model); os.IsNotExist(err) && os.Getenv("RHYAX_EMBED_MODEL") == "" {
		dir := filepath.Dir(cfg.Model)
		if err = os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		tmp, err := download(ctx, asset{weights, ModelSHA, 639150592}, dir, report("向量模型"))
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = os.Link(tmp, cfg.Model); err != nil {
			return err
		}
	}
	return checkFiles(ctx, cfg)
}
