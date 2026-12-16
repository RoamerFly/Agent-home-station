package station

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/pluginhost"
)

// The same lifecycle implementation serves desktop controls and Agent calls.
func (s *localProjectTools) changeLifecycle(ctx context.Context, host *localProjectToolHost, id string, revision int, action string, idleOnly ...bool) error {
	if action == "stop" || action == "restart" {
		var err error
		idle := len(idleOnly) > 0 && idleOnly[0]
		if idle {
			pending, e := host.store.HasUnfinishedJobs(ctx, id)
			if e != nil {
				return e
			}
			if pending || s.isActive(id) || host.controller.Status(id).ActiveCalls > 0 {
				return errors.New("工具正在处理任务，请完成后再停止或重启")
			}
			backendBusy, checkErr := s.projectBackendBusy(ctx, host.store.Account(), id)
			if checkErr != nil {
				return checkErr
			}
			if backendBusy {
				return errors.New("工具正在处理任务，请完成后再停止或重启")
			}
		}
		switch id {
		case localRVCPackage:
			if s.rvc != nil {
				err = s.rvc.Stop(ctx)
			}
		case localYuEPackage:
			if s.yue != nil {
				err = s.yue.Stop(ctx)
			}
		case localComfyPackage:
			if s.comfy != nil {
				err = s.comfy.Stop(ctx)
			}
		case localAudioCppPackage:
			if s.audio != nil {
				err = s.audio.Stop(ctx)
			}
		case localTTSPackage:
			if s.ttsCancel != nil {
				s.ttsCancel()
			}
		case localOBSPackage:
			err = s.stopOBSProcess(ctx)
		default:
			if idle {
				err = host.controller.StopIdleSession(ctx, id, revision)
			} else {
				err = host.controller.StopSession(ctx, id, revision)
			}
		}
		if err != nil || action == "stop" {
			return err
		}
	}
	fish := host.store.Account()
	switch id {
	case localRVCPackage:
		if s.rvc == nil {
			return errors.New("RVC 后端未登记")
		}
		info, err := s.rvc.Info(ctx, fish)
		if err != nil {
			return err
		}
		if len(info.Profiles) == 0 {
			return errors.New("RVC 声线未登记")
		}
		_, _, err = s.rvc.Call(ctx, fish, info.Binding, http.MethodGet, "/rvc-health?voice_profile_id="+url.QueryEscape(info.Profiles[0].ID), "", nil)
		return err
	case localYuEPackage:
		if s.yue == nil {
			return errors.New("YuE 后端未登记")
		}
		info, err := s.yue.Info(ctx, fish)
		if err != nil {
			return err
		}
		return s.yue.Use(ctx, fish, info.Binding, true, func(localComfyAudioClient) error { return nil })
	case localComfyPackage:
		if s.comfy == nil {
			return errors.New("ComfyUI 后端未登记")
		}
		info, _, err := s.comfyShared(ctx, fish)
		if err != nil {
			return err
		}
		return s.comfy.Use(ctx, fish, info.Binding, true, func(localComfyClient) error { return nil })
	case localAudioCppPackage:
		if s.audio == nil {
			return errors.New("audio.cpp 后端未登记")
		}
		return s.audio.Start(ctx, fish)
	case localTTSPackage:
		if s.tts == nil {
			return errors.New("语音后端未登记")
		}
		info, err := s.tts.Info(ctx, fish)
		if err != nil {
			return err
		}
		if len(info.Voices) == 0 {
			return errors.New("语音声线未登记")
		}
		return nil // one-shot synthesis: no idle process to invent
	case localOBSPackage:
		view, err := localOBSConfiguration(ctx, host)
		if err != nil {
			return err
		}
		if !view.Configured {
			return errors.New("OBS 预览未配置")
		}
		config, err := host.store.ConfigurationForExecution(ctx, id)
		if err != nil {
			return err
		}
		var password string
		if json.Unmarshal(config.Values["password"], &password) != nil {
			return errors.New("OBS 凭据不可读")
		}
		if err := s.ensureOBSProcess(ctx, view.Port, password); err != nil {
			return err
		}
		if s.obs.status(view).Active {
			return nil
		}
		session, err := s.obs.claim("start", s.obs.ticket())
		if err != nil {
			return err
		}
		frame, err := s.obs.read(ctx, session, view.Port, password, false)
		_, err = s.obs.finish(session, view, frame, err)
		return err
	default:
		return host.controller.Start(ctx, id, revision)
	}
}

func stationLifecycleTools() []mcptools.Tool {
	return []mcptools.Tool{mcptools.NewTool("station_tool_manage", "管理公共工具。status 查询状态，指定 tool_id 可查看授权、依赖和后端配置状态。ensure_ready 启动已启用工具；repair 在空闲时修复或重启，不重复原业务调用；其他动作为显式生命周期操作。", `{"type":"object","properties":{"action":{"type":"string","enum":["status","ensure_ready","repair","enable","start","stop","restart"]},"tool_id":{"type":"string"}},"required":["action"],"additionalProperties":false}`)}
}

func agentProjectTools(views []localProjectToolView) []pluginhost.AgentToolStatus {
	items := make([]pluginhost.AgentToolStatus, 0, len(views))
	for _, v := range views {
		items = append(items, pluginhost.AgentToolStatus{
			Native: (*pluginhost.AgentNativeTool)(v.Native), PackageVersion: v.PackageVersion, PackageDigest: v.PackageDigest, CatalogAvailable: v.CatalogAvailable,
			ExecutionHost: "station", ID: v.ID, Name: v.Name, Installed: v.Installed, Enabled: v.Enabled, Busy: v.Busy, Revision: v.Revision, State: v.State,
			RuntimeReady: v.RuntimeReady, DirectoryPackage: v.DirectoryPackage, ExternalPackage: v.ExternalPackage, Authorized: v.Authorized,
			DependenciesReady: v.DependenciesReady, BusinessState: v.BusinessState, CatalogState: v.CatalogState, InstalledDigest: v.InstalledDigest,
			InstalledVersion: v.InstalledVersion, UpdateAvailable: v.UpdateAvailable, Backends: pluginhost.AgentBackends(v.Backends),
			DeclaredCapabilities: v.DeclaredCapabilities, PendingCapabilities: v.PendingCapabilities, Transport: v.Transport,
		})
	}
	return items
}

func compactProjectToolStatus(views []localProjectToolView) []map[string]any {
	summaries := make([]map[string]any, 0, len(views))
	for _, view := range views {
		summaries = append(summaries, map[string]any{
			"id": view.ID, "name": view.Name, "installed": view.Installed,
			"enabled": view.Enabled, "state": view.State, "catalog_state": view.CatalogState,
			"runtime_ready": view.RuntimeReady, "busy": view.Busy,
			"authorized": view.Authorized, "dependencies_ready": view.DependenciesReady,
			"business_state": view.BusinessState, "native": view.Native,
		})
	}
	return summaries
}

func (t *localToolSet) callStationLifecycle(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	if t.projectTools == nil || t.inspectOnly {
		return "", errors.New("工作站工具管理不可用")
	}
	if _, err := t.access.resolve(); err != nil {
		return "", err
	}
	var in struct {
		Action string `json:"action"`
		ToolID string `json:"tool_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return "", err
	}
	s := t.projectTools
	record, err := s.home.identity.Read()
	if err != nil {
		return "", err
	}
	host, err := s.forFish(record.FishID)
	if err != nil {
		return "", err
	}
	action := strings.TrimPrefix(name, "station_tool_")
	if action == "manage" {
		action = in.Action
	}
	views := []localProjectToolView{}
	scan := scanToolDirectory(s.options.CatalogDirectory)
	sources := scan.packages
	for _, p := range s.packages(ctx, host, sources) {
		if in.ToolID != "" && in.ToolID != p.ID {
			continue
		}
		v, err := s.projectViewFor(ctx, host, p.ID, p.Name, false, sources)
		if err != nil {
			return "", err
		}
		if scan.conflicts[p.ID] {
			v.CatalogState = "duplicate"
		}
		// Owner settings cover multiple scopes. Model status reports only
		// what this foreground turn can actually invoke.
		if action == "status" && (v.ID == "web-search" || v.ID == "share-reader" || v.ID == "comfyui" || v.ID == "yue" || v.ID == "external-tools") && v.Native != nil && v.Native.Verified {
			for _, tool := range t.readers.tools(ctx) {
				if v.ID == "web-search" && tool.Name == nativeWebName || v.ID == "share-reader" && tool.Name == nativeShareName || v.ID == "comfyui" && tool.Name == nativeComfyName || v.ID == "yue" && tool.Name == nativeMusicName || v.ID == "external-tools" && tool.Name == nativeExternalName {
					v.Native.StationAuthorized = true
					if !v.Installed {
						v.BusinessState = "native_read_only"
						if tool.Name == nativeExternalName {
							v.BusinessState = "native_external"
						} else if tool.Name == nativeComfyName || tool.Name == nativeMusicName {
							v.BusinessState = "native_generation"
						}
					}
				}
			}
		}
		workshopTool := map[string]string{"rvc": nativeRVCName, "station-speech": nativeVoiceName, "media-understanding": nativeMediaName, "audio-cpp": nativeTranscriptName, "document-workshop": nativeDocumentName, "audio-workshop": nativeAudioName}[v.ID]
		if action == "status" && workshopTool != "" && v.Native != nil && v.Native.Verified {
			for _, tool := range t.nativeProjectTools(ctx) {
				if v.ID == "audio-cpp" && tool.Name == nativeSpeechName || tool.Name == workshopTool || v.ID == "document-workshop" && tool.Name == nativeDocumentOutputName {
					v.Native.StationAuthorized = true
					if !v.Installed {
						v.BusinessState = "native_read_only"
						if tool.Name != nativeDocumentName && tool.Name != nativeTranscriptName && tool.Name != nativeMediaName {
							v.BusinessState = "native_file_access"
						}
					}
					if tool.Name != nativeDocumentName {
						break
					}
				}
			}
		}
		if action == "status" && v.ID == "project-development" && v.Native != nil && v.Native.Verified && len(t.nativeProjectTools(ctx)) > 0 {
			v.Native.StationAuthorized = true
			if !v.Installed {
				v.BusinessState = "native_read_only"
				if t.nativeWritable() {
					v.BusinessState = "native_file_access"
				}
			}
		}
		views = append(views, v)
	}
	if action == "status" {
		if in.ToolID == "" {
			out, _ := json.Marshal(map[string]any{"tools": compactProjectToolStatus(views), "duplicate_ids": scan.duplicateIDs(), "detail": "station_tool_manage action=status tool_id=<id>"})
			return string(out), nil
		}
		out, _ := json.Marshal(map[string]any{"tools": agentProjectTools(views)})
		return string(out), nil
	}
	if action != "enable" && action != "start" && action != "stop" && action != "restart" && action != "ensure_ready" && action != "repair" {
		return "", errors.New("未知工具操作")
	}
	if in.ToolID == "" || len(views) != 1 {
		return "", errors.New("工具未登记，请先查看状态")
	}
	if action == "enable" && (!views[0].Installed || !views[0].ExternalPackage) {
		return "", errors.New("请由主人在项目工具中安装并授权该工具")
	}
	payload, _ := json.Marshal(map[string]any{"action": action, "revision": views[0].Revision})
	request := httptest.NewRequest(http.MethodPut, "/?view=agent", bytes.NewReader(payload)).WithContext(ctx)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	s.changeProjectTool(response, request, views[0].ID, views[0].Name)
	if response.Code != 200 {
		return "", errors.New("工作站工具操作未完成，请查询当前版本、授权、依赖及运行状态")
	}
	return response.Body.String(), nil
}
