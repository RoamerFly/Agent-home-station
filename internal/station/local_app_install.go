package station

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	appcatalog "wechat-bot/connected-apps"
	"wechat-bot/internal/fishidentity"
	"wechat-bot/internal/packagecheckout"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workbench/desktop"
	"wechat-bot/internal/workspacefs"

	"wechat-bot/internal/websession"
)

func (h *localHomeService) configureAppCatalog() {
	if h.appCatalog != "" {
		return
	}
	if executable, err := os.Executable(); err == nil {
		h.appCatalog = filepath.Join(filepath.Dir(executable), "applications")
		if _, err := os.Stat(h.appCatalog); errors.Is(err, os.ErrNotExist) {
			h.appCatalog = filepath.Join(filepath.Dir(executable), "connected-apps")
		}
	}
}

func (h *localHomeService) appInstallRoutes(s *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/local/apps/wechat/protection-summary", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		websession.Respond(w, http.StatusOK, h.projectTools.wechatProtectionSummary(r.Context()))
	}))
	mux.HandleFunc("GET /api/local/apps/catalog", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ids := appcatalog.IDs()
		rows := make([]map[string]any, 0, len(ids))
		scan := scanComponentDirectory(h.appCatalog, "app.json")
		for _, id := range ids {
			contract, _, sourceErr := h.verifyScannedAppSource(id, scan)
			if contract.Package.ID == "" {
				websession.Fail(w, http.StatusServiceUnavailable, "应用发行目录不可读")
				return
			}
			installState, installedVersion := h.appInstallState(contract)
			detached := false
			if id == "douyin" {
				saved, err := h.douyinRegistrationDetached()
				detached = err == nil && saved
			}
			catalogState := "source_only"
			if sourceErr != nil {
				catalogState = "missing"
				if h.appCatalog != "" {
					_, statErr := os.Lstat(filepath.Join(h.appCatalog, id))
					if !errors.Is(statErr, os.ErrNotExist) {
						catalogState = "invalid"
					}
				}
			}
			native := nativePreview(scan.packages[id], "app.json")
			if scan.conflicts[id] {
				catalogState = "duplicate"
			} else if native != nil {
				catalogState = native.catalogState()
			}
			mounted := h.workbenchMounted(id)
			window := desktop.AppWindow(id, false)
			if !window && !mounted && id != "wechat" && catalogState == "missing" && installState != "installed" && installState != "conflict" && !detached {
				continue
			}
			row := map[string]any{
				"id": id, "name": contract.Package.Name, "version": contract.Package.Version,
				"digest": contract.Digest, "source_available": sourceErr == nil, "state": "source_only",
				"install_state": installState, "catalog_state": catalogState, "workbench_mounted": mounted, "window_open": window,
			}
			if h.artifacts != nil && h.artifacts.chat != nil {
				row["switch"] = h.artifacts.chat.applicationSwitch(id)
				if id == "wechat" && row["switch"] == "not_connected" {
					if status := h.projectTools.compatibilityWechat(r.Context()); status != nil {
						row["compatibility"] = status
						if status.Online {
							row["switch"] = "on"
							if !status.BotRunning {
								row["switch"] = "off"
							}
						}
					}
				}
				if _, ok := h.artifacts.chat.applications.Lookup(id); ok {
					if caps, e := appcatalog.ManagementCapabilities(id); e == nil {
						row["capabilities"] = caps
					}
				}
				if sourceErr == nil {
					if stamp := h.artifacts.chat.appSourceBinding(id, contract.Digest); stamp != "" {
						row["source_binding"] = stamp
					}
				}
			}
			if native != nil {
				row["native"] = native
				row["state"] = catalogState
			}
			if installedVersion != "" {
				row["installed_version"] = installedVersion
			}
			if id == "douyin" {
				row["detached"] = detached
			}
			rows = append(rows, row)
		}
		websession.Respond(w, http.StatusOK, map[string]any{"applications": rows})
	}))
	mux.HandleFunc("POST /api/local/apps/{app}/activate", s.Protect(func(w http.ResponseWriter, r *http.Request) {
		record, err := h.identity.Read()
		if err != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess {
			websession.Fail(w, http.StatusForbidden, "请先登录工作站")
			return
		}
		if !desktop.AppWindow(r.PathValue("app"), true) {
			websession.Fail(w, http.StatusConflict, "找不到已打开的独立窗口，请刷新应用列表")
			return
		}
		websession.Respond(w, http.StatusOK, map[string]bool{"window_open": true})
	}))
	mux.HandleFunc("POST /api/local/apps/{app}/install", s.Protect(h.installAppSource))
}

// appInstallState reports the checked-out source separately from the bundled
// source.  A normal checkout is deliberately editable: only its descriptor is
// immutable.  In particular, workspace files may change without making the
// application look untrusted or inviting an automatic overwrite.
func (h *localHomeService) appInstallState(contract appcatalog.Contract) (state, version string) {
	record, err := h.identity.Read()
	if err != nil || record.LocalOwner == nil || !fishidentity.ValidFishID(record.FishID) {
		return "unavailable", ""
	}
	homePath, err := h.directory(record)
	if err != nil {
		return "unavailable", ""
	}
	// A paused home remains observable by its authenticated owner.  The POST
	// path still requires HomeAccess, but hiding the existing checkout here
	// would make a pause appear as data loss.
	home, err := workspacefs.OpenPath(homePath)
	if err != nil {
		return "unavailable", ""
	}
	defer home.Close()
	parent, err := workspacefs.OpenExistingDirectory(home, "Connected Apps")
	if errors.Is(err, os.ErrNotExist) {
		return "not_installed", ""
	}
	if err != nil {
		return "conflict", ""
	}
	defer parent.Close()
	installed, err := workspacefs.OpenExistingDirectory(parent, contract.Package.ID)
	if errors.Is(err, os.ErrNotExist) {
		return "not_installed", ""
	}
	if err != nil {
		return "conflict", ""
	}
	defer installed.Close()
	digest, descriptor, err := installedAppDescriptor(installed)
	if err != nil || descriptor.ID != contract.Package.ID {
		return "conflict", ""
	}
	version = descriptor.Version
	if digest != contract.Digest {
		return "conflict", version
	}
	return "installed", version
}

// installedAppDescriptor performs the only inspection needed for an editable
// checkout.  os.Root plus OpenRegular prevents a foreign link from being read;
// it intentionally does not walk workspace files owned by the companion.
func installedAppDescriptor(root *os.Root) (string, pluginhost.Package, error) {
	var descriptor pluginhost.Package
	info, err := root.Lstat("app.json")
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", descriptor, errors.New("应用安装声明不可读")
	}
	file, err := workspacefs.OpenRegular(root, "app.json")
	if err != nil {
		return "", descriptor, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return "", descriptor, errors.New("应用安装声明不可读")
	}
	if err := json.Unmarshal(data, &descriptor); err != nil || descriptor.ID == "" || descriptor.Version == "" {
		return "", descriptor, errors.New("应用安装声明无效")
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), descriptor, nil
}

func appDescriptorDigest(root *os.Root) (string, error) {
	file, err := workspacefs.OpenRegular(root, "app.json")
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil || len(data) > 1<<20 {
		return "", errors.New("应用发行声明不可读")
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}

func (h *localHomeService) verifyAppSource(id string) (appcatalog.Contract, string, error) {
	return h.verifyScannedAppSource(id, scanComponentDirectory(h.appCatalog, "app.json"))
}

func (h *localHomeService) verifyScannedAppSource(id string, scan toolDirectoryScan) (appcatalog.Contract, string, error) {
	contract, err := appcatalog.Lookup(id)
	if err != nil {
		return contract, "", err
	}
	if scan.conflicts[id] || scan.packages[id].Runtime.Transport == "native-cli" {
		return contract, "", errors.New("独立应用或重复目录不能用作源码安装包")
	}
	directory := filepath.Join(h.appCatalog, id)
	if h.appCatalog == "" {
		return contract, "", errors.New("本机未提供应用发行源")
	}
	if err := appcatalog.VerifySource(directory, contract); err != nil {
		return contract, "", err
	}
	return contract, directory, nil
}

// Installation prepares editable application source only. Account connection,
// credentials and runtime permissions stay in their existing host registries.
func (h *localHomeService) installAppSource(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Digest   string `json:"digest"`
		Revision uint64 `json:"revision"`
	}
	if !websession.Decode(w, r, &in) {
		return
	}
	h.appInstallMu.Lock()
	defer h.appInstallMu.Unlock()
	record, err := h.identity.Read()
	if err != nil || record.LocalOwner == nil || !record.LocalOwner.HomeAccess || record.LocalOwner.Revision != in.Revision {
		websession.Fail(w, http.StatusConflict, fishidentity.ErrHomeRevisionConflict.Error())
		return
	}
	id := r.PathValue("app")
	contract, sourcePath, err := h.verifyAppSource(id)
	if err != nil || contract.Digest != in.Digest {
		websession.Fail(w, http.StatusConflict, "请刷新应用发行目录后重试")
		return
	}
	homePath, err := h.directory(record)
	if err != nil {
		logFailure("应用接入目录", err)
		websession.Fail(w, http.StatusConflict, failureMessage(err, "应用接入目录不可用"))
		return
	}
	home, err := workspacefs.EnsurePath(homePath)
	if err != nil {
		logFailure("应用家目录", err)
		websession.Fail(w, http.StatusConflict, failureMessage(err, "应用家目录不可用"))
		return
	}
	defer home.Close()
	parent, err := workspacefs.EnsureDirectory(home, "Connected Apps")
	if err != nil {
		logFailure("应用源码目录", err)
		websession.Fail(w, http.StatusConflict, failureMessage(err, "家目录中的应用源码目录不可用"))
		return
	}
	defer parent.Close()
	result := func(state string) {
		websession.Respond(w, http.StatusOK, map[string]any{"id": id, "digest": contract.Digest, "result": state,
			"state": "source_only", "connected": false, "directory": filepath.Join(homePath, "Connected Apps", id)})
	}
	if exists, err := packagecheckout.ExistingDirectory(parent, id); err != nil {
		logFailure("应用目录检查", err)
		websession.Fail(w, http.StatusConflict, failureMessage(err, "应用目录状态暂不可读"))
		return
	} else if exists {
		existing, err := parent.OpenRoot(id)
		if err != nil {
			logFailure("应用目录打开", err)
			websession.Fail(w, http.StatusConflict, failureMessage(err, "应用目录暂不可读"))
			return
		}
		digest, err := appDescriptorDigest(existing)
		_ = existing.Close()
		if err != nil || digest != contract.Digest {
			websession.Fail(w, http.StatusConflict, "应用目录已存在不同版本，请先保留并整理已有修改")
			return
		}
		result("existing")
		return
	}
	source, err := os.OpenRoot(sourcePath)
	if err != nil {
		logFailure("随包应用源码", err)
		websession.Fail(w, http.StatusConflict, failureMessage(err, "随包应用源码不可用"))
		return
	}
	defer source.Close()
	stageName, stage, err := packagecheckout.NewStage(parent)
	if err != nil {
		logFailure("应用安装暂存", err)
		websession.Fail(w, http.StatusConflict, failureMessage(err, "无法创建安装暂存目录"))
		return
	}
	defer func() {
		_ = stage.Close()
		if stageName != "" {
			_ = parent.RemoveAll(stageName)
		}
	}()
	_, err = packagecheckout.CopySource(r.Context(), source, stage, "app.json", contract.Digest, contract.Package.Files)
	if err == nil {
		err = stage.Close()
	}
	if err != nil {
		websession.Fail(w, http.StatusConflict, "接入版本安装未完成，请重新检查应用目录")
		return
	}
	// Keep revocation and publishing in the same identity critical section.
	err = h.identity.GuardHome(record.FishID, record.LocalOwner.ID, record.LocalOwner.Revision, func(fishidentity.Record) error {
		return parent.Rename(stageName, id)
	})
	if errors.Is(err, fishidentity.ErrHomeRevisionConflict) || errors.Is(err, fishidentity.ErrRegistryBusy) {
		websession.Fail(w, http.StatusConflict, fishidentity.ErrHomeRevisionConflict.Error())
		return
	}
	if err != nil {
		websession.Fail(w, http.StatusConflict, "应用目录发布失败，请检查现有目录后重试")
		return
	}
	stageName = ""
	result("created")
}
