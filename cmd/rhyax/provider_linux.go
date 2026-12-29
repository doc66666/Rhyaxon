package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

const canSaveProvider = true

// Headless and graphical sessions must work without a desktop keyring.
// This protects the model file alone; anyone with access to both files
// (including a process running under this uid) can recover the credential.
func linuxHome() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "Rhyaxon")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || st.Mode().Perm()&0077 != 0 {
		return "", errors.New("请将 " + dir + " 设为当前用户的私有目录（chmod 700）")
	}
	return dir, nil
}

func sealProvider(data []byte, open bool) ([]byte, error) {
	dir, err := linuxHome()
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, ".model-key")
	var key [32]byte
	defer clear(key[:])
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) && !open {
		rand.Read(key[:])
		tmp, e := os.CreateTemp(dir, ".key-*")
		if e != nil {
			return nil, e
		}
		defer os.Remove(tmp.Name())
		_, e = tmp.Write(key[:])
		if e == nil {
			e = tmp.Sync()
		}
		if closeErr := tmp.Close(); e == nil {
			e = closeErr
		}
		if e != nil {
			return nil, e
		}
		if e = os.Link(tmp.Name(), path); e != nil && !os.IsExist(e) {
			return nil, e
		}
		f, err = os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) || st.Size() != int64(len(key)) {
		return nil, errors.New("本机模型密钥文件或权限异常")
	}
	if _, err = io.ReadFull(f, key[:]); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	context := []byte("Rhyaxon Linux provider v1")
	if open {
		return aead.Open(nil, nil, data, context)
	}
	return aead.Seal(nil, nil, data, context), nil
}
