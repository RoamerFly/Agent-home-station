package wechatdesktop

import (
	"archive/zip"
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"wechat-bot/internal/linuxnative"
	"wechat-bot/internal/workspacefs"
)

// The Windows builder replaces this marker with only digest-verified files.
//
//go:embed native.payload
var nativeBundle []byte

func extractNative(bin string) error {
	archive, err := zip.NewReader(bytes.NewReader(nativeBundle), int64(len(nativeBundle)))
	if err != nil {
		return err
	}
	exe := false
	for _, file := range archive.File {
		if !filepath.IsLocal(file.Name) || filepath.Base(file.Name) != file.Name || !file.Mode().IsRegular() ||
			(file.Name != "wx.exe" && filepath.Ext(file.Name) != ".dll") {
			return errors.New("微信原生组件文件名异常")
		}
		in, err := file.Open()
		if err != nil {
			return err
		}
		dst, err := os.OpenFile(filepath.Join(bin, file.Name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(dst, in)
		if err = errors.Join(copyErr, dst.Close(), in.Close()); err != nil {
			return err
		}
		exe = exe || file.Name == "wx.exe"
	}
	if !exe {
		return errors.New("微信原生程序缺失")
	}
	return nil
}

const configName = "native-server.toml"
const schema = "schemaVersion = 1\n"

func prepareNative(root *os.Root) error {
	// The daemon requires a non-inheriting ACL and an explicit owner even
	// when launched under an elevated Windows token. Never take over an
	// existing directory by replacing its owner or broadening access.
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sid := user.User.Sid.String()
	acl, err := windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;OICI;FA;;;" + sid + ")(A;OICI;FA;;;SY)")
	if err != nil {
		return err
	}
	path, err := windows.UTF16PtrFromString(filepath.Join(root.Name(), "native"))
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: acl}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err = windows.CreateDirectory(path, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return err
	}
	data, err := workspacefs.OpenExistingDirectory(root, "native")
	if err != nil {
		return err
	}
	defer data.Close()
	for _, name := range []string{configName, "api-token"} {
		info, e := data.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !info.Mode().IsRegular() {
			return errors.New("微信原生配置路径不可用")
		}
	}
	f, err := data.OpenFile(configName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		b, e := data.ReadFile(configName)
		if e != nil || string(b) != schema {
			return errors.New("微信原生配置异常，未覆盖原文件")
		}
		return nil
	}
	if err != nil {
		return err
	}
	_, err = f.WriteString(schema)
	return errors.Join(err, f.Close())
}

func startNative(root *os.Root, dir string) (*linuxnative.Sender, func() error, error) {
	if err := prepareNative(root); err != nil {
		return nil, nil, err
	}
	data := filepath.Join(dir, "native")
	bin, err := os.MkdirTemp(dir, "wx-runtime-")
	if err != nil {
		return nil, nil, err
	}
	var proc *child
	ready := false
	clean := func() error {
		if proc != nil {
			proc.close()
		}
		return root.RemoveAll(filepath.Base(bin))
	}
	defer func() {
		if !ready {
			clean()
		}
	}()
	if err = extractNative(bin); err != nil {
		return nil, nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	addr := ln.Addr().String()
	ln.Close()
	proc, err = launchNative(bin, data, addr)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg := linuxnative.Config{URL: "http://" + addr, TokenFile: filepath.Join(data, "api-token"), Account: "desktop", VerifyPeer: proc.verifyPeer}
	for proc.alive() {
		select {
		case <-ctx.Done():
			return nil, nil, errors.New("微信原生服务启动超时")
		case <-time.After(200 * time.Millisecond):
		}
		client, e := linuxnative.NewAdmin(cfg)
		if e != nil {
			continue
		}
		proof, e := client.DaemonStatus(ctx)
		if e != nil {
			continue
		}
		if proof.PID != int(proc.pid) || !strings.EqualFold(filepath.Clean(strings.TrimPrefix(proof.DataDirectory, `\\?\`)), data) {
			return nil, nil, errPeer
		}
		ready = true
		return client, func() error {
			stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := client.ShutdownOwnedDaemon(stop, proof); err != nil {
				return errors.Join(err, clean())
			}
			return errors.Join(proc.wait(), clean())
		}, nil
	}
	return nil, nil, errors.New("微信原生服务提前退出，未连接其他微信实例")
}
