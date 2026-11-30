//go:build linux && !android

// Package openh264 loads Cisco's pinned Linux OpenH264 releases.
package openh264

import (
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const origin = "https://ciscobinary.openh264.org/"
const installAdvice = "请联网重试，或安装 gstreamer1.0-plugins-ugly、gstreamer1.0-libav 或 gstreamer1.0-plugins-bad"
const LicenseURL = "https://www.openh264.org/BINARY_LICENSE.txt"

const maxArchive = 2 << 20
const maxLibrary = 8 << 20

type release struct {
	name                     string
	archiveHash, libraryHash [32]byte
}

func checksum(s string) [32]byte {
	v, err := hex.DecodeString(s)
	if err != nil || len(v) != sha256.Size {
		panic("invalid pinned OpenH264 SHA-256")
	}
	return [32]byte(v)
}

var packages = map[string]release{
	"amd64": {"libopenh264-2.6.0-linux64.8.so",
		checksum("27ab53323c110b76214c1c72222f459d17febbcd1e252136cadc292b0308d75b"),
		checksum("2f0cde7c6a6abcf5cae76942894ea42897fa677bce4ed6c91a24dd1b041d5f04")},
	"arm64": {"libopenh264-2.6.0-linux-arm64.8.so",
		checksum("a78aea7970150f46bcd3bb7994c9e6dd90bd7a9ea785920f5a73f6964e3fcda7"),
		checksum("12e7b33623667cdab0e575170c147b1b36eadb77d0d2aa7ceb5afd3e58902140")},
}

var downloads = make(chan struct{}, 1)

var ciscoClient = &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
	if len(via) >= 5 || r.URL.Scheme != "https" || r.URL.Host != "ciscobinary.openh264.org" {
		return errors.New("思科 OpenH264 下载地址发生意外跳转")
	}
	return nil
}}

func Library(ctx context.Context, confirm func(context.Context) bool) (string, error) {
	p, ok := packages[runtime.GOARCH]
	if !ok {
		return "", errors.New("思科 OpenH264 不支持当前架构")
	}
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	return install(ctx, filepath.Join(data, "kkdesk", "openh264"), p, ciscoClient, confirm)
}

func install(ctx context.Context, dir string, p release, client *http.Client, confirm func(context.Context) bool) (string, error) {
	select {
	case downloads <- struct{}{}:
		defer func() { <-downloads }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	path := filepath.Join(dir, p.name)
	if f, err := os.Open(path); err == nil {
		cached, readErr := readLimited(f, maxLibrary)
		f.Close()
		if readErr == nil && sha256.Sum256(cached) == p.libraryHash {
			return path, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if confirm == nil || !confirm(ctx) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("未授权下载思科 OpenH264。%s", installAdvice)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", origin+p.name+".bz2", nil)
	if err != nil {
		return "", err
	}
	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("下载思科 OpenH264 失败。%s（%w）", installAdvice, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载思科 OpenH264 失败（HTTP %d）。%s", res.StatusCode, installAdvice)
	}
	packed, err := readLimited(res.Body, maxArchive)
	if err != nil {
		return "", fmt.Errorf("读取思科 OpenH264 下载失败。%s（%w）", installAdvice, err)
	}
	if sha256.Sum256(packed) != p.archiveHash {
		return "", fmt.Errorf("思科 OpenH264 下载校验失败。%s", installAdvice)
	}
	unpacked, err := readLimited(bzip2.NewReader(bytes.NewReader(packed)), maxLibrary)
	if err != nil || sha256.Sum256(unpacked) != p.libraryHash {
		return "", fmt.Errorf("思科 OpenH264 解压校验失败。%s", installAdvice)
	}
	if err := store(dir, path, unpacked); err != nil {
		return "", fmt.Errorf("保存思科 OpenH264 失败: %w", err)
	}
	return path, nil
}

func readLimited(r io.Reader, maximum int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maximum+1))
	if err == nil && int64(len(b)) > maximum {
		err = errors.New("文件大小超过限制")
	}
	return b, err
}

func store(dir, path string, data []byte) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".openh264-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
