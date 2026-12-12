using System;
using System.Collections.Generic;
using System.Globalization;
using System.IO;
using System.Linq;
using System.Net.Http;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

namespace WechatAgent.Desktop {
    // Owns only the WeChat child launched for this station. The host supplies
    // the deployment and reports when its own server has drained.
    internal sealed class WechatStationRuntime : IDisposable {
        static readonly TimeSpan NativeStartupTimeout = TimeSpan.FromSeconds(60);
        readonly Deployment d;
        readonly HttpClient nativeApi = new HttpClient(new HttpClientHandler { UseProxy = false, AllowAutoRedirect = false }) { Timeout = TimeSpan.FromSeconds(3) };
        OwnedProcess native;
        ProcessJob job;
        FileStream nativeRunGate;
        string nativeServerId, nativeGeneration, nativeToken, nativeStopEpoch;
        bool nativeAdmitted;

        internal WechatStationRuntime(Deployment deployment) { d = deployment; }
        bool UsesPortableData { get { return d.UsesPortableStationData(AppDomain.CurrentDomain.BaseDirectory); } }
        internal int PID { get { return native == null ? 0 : native.ID; } }
        internal bool Available { get { return nativeAdmitted && native != null && native.Alive; } }

        static bool Contains(string parent, string child) {
            parent = WindowsRuntime.ComparablePath(parent).TrimEnd(Path.DirectorySeparatorChar) + Path.DirectorySeparatorChar;
            child = WindowsRuntime.ComparablePath(child).TrimEnd(Path.DirectorySeparatorChar) + Path.DirectorySeparatorChar;
            return String.Equals(parent, child, StringComparison.OrdinalIgnoreCase) || child.StartsWith(parent, StringComparison.OrdinalIgnoreCase);
        }
        static void NoLinkedFile(string path) {
            if (File.Exists(path) && (File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0) throw new InvalidOperationException("微信原生配置和令牌文件不能使用链接。");
        }
        internal static void ValidateLayout(Deployment d) {
            var nativeRoot = d.StationNativeRoot;
            var appRoot = Path.GetDirectoryName(nativeRoot);
            if (Contains(d.StationWorkspace, appRoot) || Contains(appRoot, d.StationWorkspace))
                throw new InvalidOperationException("本机成长站工作区不能与微信应用私有目录重叠。请在配置中设置独立 workspace_root。");
            // Old desktop native deployments have this exact root layout; a
            // station must never reinterpret it as its own private state.
            if (File.Exists(Path.Combine(d.Root, "api-token")) && Directory.Exists(Path.Combine(d.Root, "admin")))
                throw new InvalidOperationException("data_root 看起来是旧版微信原生数据目录，拒绝接管。请为本机成长站选择独立 data_root。");
            WindowsRuntime.NoLinks(nativeRoot);
            NoLinkedFile(Path.Combine(nativeRoot, "native-server.toml"));
            NoLinkedFile(Path.Combine(nativeRoot, "api-token"));
        }
        void AdmitNativeDirectories() {
            var nativeRoot = d.StationNativeRoot;
            WindowsRuntime.PrivateDirectory(d.StationLifecycleRoot, UsesPortableData);
            WindowsRuntime.PrivateDirectory(Path.Combine(d.Root, "applications"), UsesPortableData);
            WindowsRuntime.PrivateDirectory(Path.Combine(d.Root, "applications", "wechat"), UsesPortableData);
            WindowsRuntime.PrivateDirectory(nativeRoot, UsesPortableData);
        }
        void RejectOfflineNativeRelease() {
            var marker = Path.Combine(WindowsRuntime.ComparablePath(d.StationLifecycleRoot), "station-native-release.json");
            try {
                var attributes = File.GetAttributes(marker);
                if ((attributes & FileAttributes.ReparsePoint) != 0)
                    throw new InvalidOperationException("本机成长站离线放行记录不能使用链接，拒绝启动微信原生服务。");
                throw new InvalidOperationException("此数据目录已记录离线放行意图，拒绝重新启动微信原生服务。请先由当前管理站核对并处理放行记录。");
            } catch (FileNotFoundException) {
                // No durable release intent: the lock holder may continue its
                // own start sequence.
            } catch (DirectoryNotFoundException error) {
                throw new InvalidOperationException("无法安全核对离线放行记录，拒绝启动微信原生服务。", error);
            } catch (UnauthorizedAccessException error) {
                throw new InvalidOperationException("无法安全读取离线放行记录，拒绝启动微信原生服务。", error);
            } catch (IOException error) {
                throw new InvalidOperationException("无法安全读取离线放行记录，拒绝启动微信原生服务。", error);
            }
        }
        void BeginNativeRun() {
            var path = Path.Combine(WindowsRuntime.ComparablePath(d.StationLifecycleRoot), "station-native-run.lock");
            NoLinkedFile(path);
            var gate = new FileStream(path, FileMode.OpenOrCreate, FileAccess.ReadWrite, FileShare.ReadWrite);
            try {
                try { gate.Lock(0, 1); }
                catch (IOException) { throw new InvalidOperationException("此本机成长站数据目录正在由另一个桌面实例使用（station-native-run.lock）。"); }
                // The Go station writes this durable intent before releasing
                // the old native claim.  Hold the same gate before checking so
                // a restarted desktop cannot erase the stop proof or create a
                // child in the release window.
                RejectOfflineNativeRelease();
                nativeRunGate = gate;
            } catch { gate.Dispose(); throw; }
        }
        void EndNativeRun() {
            var gate = nativeRunGate; nativeRunGate = null;
            if (gate == null) return;
            try { gate.Unlock(0, 1); }
            finally { gate.Dispose(); }
        }
        string NativeStopStatePath() { return Path.Combine(WindowsRuntime.ComparablePath(d.StationLifecycleRoot), "station-native-stop.json"); }
        void WriteNativeStopState(string state, string epoch, string serverId, string generation) {
            if (state != "starting" && state != "stopped") throw new ArgumentException("本机成长站停止状态无效。", "state");
            if (String.IsNullOrEmpty(epoch) || epoch.Length != 32 || !epoch.All(c => (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')))
                throw new ArgumentException("本机成长站停止标识无效。", "epoch");
            var dataRoot = WindowsRuntime.ComparablePath(d.Root);
            WindowsRuntime.NoLinks(dataRoot);
            var path = NativeStopStatePath();
            if (File.Exists(path) && (File.GetAttributes(path) & FileAttributes.ReparsePoint) != 0)
                throw new InvalidOperationException("本机成长站停止记录不能使用链接。");
            var temp = path + "." + Guid.NewGuid().ToString("N") + ".tmp";
            var text = Deployment.Json.Serialize(new {
                version = 1, state = state, epoch = epoch, data_root = dataRoot,
                native_server_id = serverId ?? "", native_ownership_generation = generation ?? "",
                at = DateTime.UtcNow.ToString("o", CultureInfo.InvariantCulture)
            });
            try {
                var bytes = new UTF8Encoding(false).GetBytes(text);
                using (var file = new FileStream(temp, FileMode.CreateNew, FileAccess.Write, FileShare.None, 4096, FileOptions.WriteThrough)) {
                    file.Write(bytes, 0, bytes.Length); file.Flush(true);
                }
                if (File.Exists(path)) File.Replace(temp, path, null); else File.Move(temp, path);
            } finally {
                if (File.Exists(temp)) File.Delete(temp);
            }
        }
        static void WriteNativeConfig(string nativeRoot) {
            var path = Path.Combine(nativeRoot, "native-server.toml");
            NoLinkedFile(path);
            if (!File.Exists(path)) using (var file = new FileStream(path, FileMode.CreateNew, FileAccess.Write, FileShare.Read)) {
                var bytes = new UTF8Encoding(false).GetBytes("schemaVersion = 1\n"); file.Write(bytes, 0, bytes.Length);
            }
            var text = File.ReadAllText(path, Encoding.UTF8);
            if (text.IndexOf("schemaVersion = 1", StringComparison.Ordinal) < 0)
                throw new InvalidOperationException("本机成长站微信配置版本不受支持；仅接受 schemaVersion = 1 的私有配置。");
        }
        HttpRequestMessage NativeMessage(string path, object body) {
            var request = new HttpRequestMessage(body == null ? HttpMethod.Get : HttpMethod.Post, d.StationNativeUrl + path);
            if (String.IsNullOrEmpty(nativeToken)) {
                var token = Path.Combine(d.StationNativeRoot, "api-token"); NoLinkedFile(token);
                nativeToken = File.ReadAllText(token, Encoding.UTF8).Trim();
                if (nativeToken == "") throw new InvalidOperationException("微信原生服务令牌为空，拒绝连接。");
            }
            request.Headers.Authorization = new System.Net.Http.Headers.AuthenticationHeaderValue("Bearer", nativeToken);
            if (body != null) request.Content = new StringContent(Deployment.Json.Serialize(body), Encoding.UTF8, "application/json");
            return request;
        }
        async Task<Dictionary<string, object>> NativeRequest(string path, object body, CancellationToken cancel = default(CancellationToken)) {
            using (var request = NativeMessage(path, body)) using (var response = await nativeApi.SendAsync(request, cancel)) {
                response.EnsureSuccessStatusCode();
                return Deployment.Json.Deserialize<Dictionary<string, object>>(await response.Content.ReadAsStringAsync());
            }
        }
        async Task WaitForNative(CancellationToken cancel) {
            // An existing profile can take longer to open than a fresh store.
            using (var startup = CancellationTokenSource.CreateLinkedTokenSource(cancel)) {
                startup.CancelAfter(NativeStartupTimeout);
                try {
                    while (true) {
                        startup.Token.ThrowIfCancellationRequested();
                        if (native == null || !native.Alive) throw new InvalidOperationException("本机成长站微信原生服务启动失败，请查看 data/main_setting/logs/wechat-native.log。");
                        try {
                            var value = await NativeRequest("/v1/status", null, startup.Token);
                            startup.Token.ThrowIfCancellationRequested();
                            if (Convert.ToInt32(value["pid"]) != native.ID || !String.Equals(WindowsRuntime.ComparablePath(Deployment.Text(value, "dataDir")), WindowsRuntime.ComparablePath(d.StationNativeRoot), StringComparison.OrdinalIgnoreCase))
                                throw new InvalidOperationException("微信原生服务实例身份或数据目录不匹配，拒绝接管。");
                            nativeServerId = Deployment.Text(value, "serverId"); nativeGeneration = Deployment.Text(value, "ownershipGeneration");
                            if (nativeServerId == "" || nativeGeneration == "") throw new InvalidOperationException("微信原生服务缺少归属信息，拒绝接管。");
                            nativeAdmitted = true;
                            return;
                        } catch (HttpRequestException) { } catch (TaskCanceledException) { } catch (FileNotFoundException) { }
                        // The owned daemon can still be writing its newly created token.
                        catch (IOException error) {
                            if (error.HResult != unchecked((int)0x80070020) && error.HResult != unchecked((int)0x80070021)) throw;
                        }
                        await Task.Delay(300, startup.Token);
                    }
                } catch (OperationCanceledException) {
                    if (cancel.IsCancellationRequested || !startup.IsCancellationRequested) throw;
                    throw new InvalidOperationException("等待微信原生服务就绪超时（" + NativeStartupTimeout.TotalSeconds +
                        " 秒），请查看 data/main_setting/logs/wechat-native.log。");
                }
            }
        }
        async Task<bool> StopNative(bool startupFailure) {
            var owned = native; native = null;
            if (owned == null) return false;
            Exception failure = null;
            var graceful = false;
            try {
                if (owned.Alive && nativeAdmitted && !String.IsNullOrEmpty(nativeServerId) && !String.IsNullOrEmpty(nativeGeneration)) {
                    await NativeRequest("/v1/daemon/shutdown", new { pid = owned.ID, serverId = nativeServerId, ownershipGeneration = nativeGeneration });
                    await owned.WaitStopped();
                    graceful = owned.ExitCode == 0;
                } else if (owned.Alive && startupFailure) {
                    owned.StopUnadmitted();
                    await owned.WaitStopped();
                }
                else if (owned.Alive) throw new InvalidOperationException("微信原生服务缺少启动时确认的归属信息，拒绝结束它。");
            } catch (Exception error) {
                failure = new InvalidOperationException("微信原生服务未能正常停止；仅此桌面实例拥有的进程将由进程隔离回收。请查看 data/station/logs/wechat-native.log。", error);
            } finally { owned.Dispose(); nativeAdmitted = false; nativeServerId = nativeGeneration = nativeToken = null; }
            if (failure != null) throw failure;
            return graceful;
        }
        async Task Launch(CancellationToken cancel) {
            if (!File.Exists(d.StationNativeExe)) throw new InvalidOperationException("Missing WeChat native executable.");
            WindowsRuntime.VerifyNativeBundle(d.StationNativeExe, true);
            WindowsRuntime.FreePort(d.StationNativeUrl);
            AdmitNativeDirectories(); WriteNativeConfig(d.StationNativeRoot);
            // A new launch invalidates any prior clean-stop evidence
            // before either owned child is created.  Failed and forced
            // starts deliberately leave this record at "starting".
            nativeStopEpoch = Guid.NewGuid().ToString("N");
            WriteNativeStopState("starting", nativeStopEpoch, "", "");
            // Empty explicit environment: OwnedProcess clears WECHAT_/
            // XDG_ values, and this child inherits no station secrets.
            job = new ProcessJob();
            native = OwnedProcess.Start(d.StationNativeExe, new [] { "--json", "--server-config", Path.Combine(d.StationNativeRoot, "native-server.toml"), "--data-dir", d.StationNativeRoot, "--listen", d.StationNativeUrl.Substring("http://".Length), "serve" }, Path.GetDirectoryName(d.StationNativeExe), new Dictionary<string, string>(), Path.Combine(d.Root, "main_setting", "logs", "wechat-native.log"), job, true);
            await WaitForNative(cancel);
        }
        internal async Task Start(CancellationToken cancel) {
            // A contested lease or durable release intent is a hard fence.
            BeginNativeRun();
            Exception launchFailure = null;
            try {
                await Launch(cancel);
                return;
            } catch (Exception error) { launchFailure = error; }
            if (launchFailure == null) return;
            var failure = launchFailure;
            var foreignPort = failure is InvalidOperationException && failure.Message.IndexOf("本机端口", StringComparison.Ordinal) >= 0 && failure.Message.IndexOf("已占用", StringComparison.Ordinal) >= 0;
            try { await StopNative(true); }
            catch (Exception cleanup) { failure = new AggregateException(launchFailure, cleanup); }
            finally {
                nativeStopEpoch = null;
                CloseJob();
                EndNativeRun();
                try {
                    var log = Path.Combine(d.Root, "main_setting", "logs", "wechat-native.log");
                    Directory.CreateDirectory(Path.GetDirectoryName(log));
                    File.AppendAllText(log, DateTime.UtcNow.ToString("o") + " {\"event\":\"native_start_failed\",\"error\":\"" +
                        launchFailure.GetType().Name + ": " + launchFailure.Message.Replace("\\", "\\\\").Replace("\"", "\\\"") + "\"}" + Environment.NewLine, new UTF8Encoding(false));
                } catch { }
            }
            if (cancel.IsCancellationRequested) throw new OperationCanceledException(cancel);
            // A foreign native port is deliberately not reclaimed. Keep the
            // local station available for inspection, but release the native
            // lease so the owner can free the port and retry.
            if (foreignPort) {
                System.Diagnostics.Trace.TraceWarning("WeChat native port is occupied; local station remains available without native takeover.");
                return;
            }
            throw new InvalidOperationException("微信原生服务启动失败，工作站未接管微信；请查看微信运行日志后重试。", failure);
        }

        internal void AddServerArguments(List<string> args) {
            if (!Available) return;
            args.Add("--wechat-native-url"); args.Add(d.StationNativeUrl);
            args.Add("--wechat-native-pid"); args.Add(PID.ToString(CultureInfo.InvariantCulture));
        }

        internal async Task Stop(bool hostDrained, bool startupFailure) {
            var epoch = nativeStopEpoch;
            var serverId = nativeServerId;
            var generation = nativeGeneration;
            try {
                var graceful = await StopNative(startupFailure);
                CloseJob();
                if (hostDrained && graceful && !String.IsNullOrEmpty(epoch))
                    WriteNativeStopState("stopped", epoch, serverId, generation);
            } finally {
                nativeStopEpoch = null;
                CloseJob();
                EndNativeRun();
            }
        }

        void CloseJob() { if (job != null) { job.Dispose(); job = null; } }

        public void Dispose() {
            nativeApi.Dispose();
            if (native != null) { native.Dispose(); native = null; }
            CloseJob();
            EndNativeRun();
        }
    }
}
