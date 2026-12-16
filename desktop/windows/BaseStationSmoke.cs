// Test runner compiled into a temporary copy ONLY. Exercise the actual packaged
// MainForm and WebView2 without touching the normal desktop's singleton/events.
using System;
using System.Drawing;
using System.IO;
using System.Reflection;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;

internal static class BaseStationSmoke {
    const BindingFlags Instance = BindingFlags.Instance | BindingFlags.NonPublic | BindingFlags.Public;
    const BindingFlags Static = BindingFlags.NonPublic | BindingFlags.Static;
    static Assembly station;
    static Form form;
    static Type StationType(string name) {
        return station.GetType("WechatAgent.Desktop." + name, true);
    }

    [STAThread]
    static int Main(string[] args) {
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        var root = AppDomain.CurrentDomain.BaseDirectory;
        if (!File.Exists(Path.Combine(root, ".isolated-smoke")) || args.Length != 2) return 2;
        station = Assembly.LoadFrom(Path.Combine(root, "AgentHomeStation.exe"));
        StationType("Program").GetMethod("RegisterDependencies", Static).Invoke(null, null);
        var type = StationType("Deployment");
        var path = (string)type.GetMethod("FindWorkspace", Static).Invoke(null, new object[] { new string[0] });
        if (Path.GetFullPath(path) != Path.GetFullPath(root)) throw new Exception("unexpected package path");
        var deployment = type.GetMethod("Load", Static).Invoke(null, new object[] { path });
        if (!(bool)type.GetProperty("LocalStation", Instance).GetValue(deployment, null) ||
            (bool)type.GetProperty("LocalStationNative", Instance).GetValue(deployment, null) ||
            (string)type.GetField("Root", Instance).GetValue(deployment) != Path.Combine(root, "data"))
            throw new Exception("expected isolated base deployment");
        var name = @"Local\RoamerFly.BaseStationSmoke." + Guid.NewGuid().ToString("N");
        var singleton = StationType("DesktopInstance");
        int result = 1;
        using (var owner = (IDisposable)Activator.CreateInstance(singleton, Instance, null, new object[]{name}, null))
        using (form = (Form)Activator.CreateInstance(StationType("MainForm"), Instance, null, new object[]{deployment, owner}, null)) {
            var exit = (EventWaitHandle)singleton.GetProperty("ExitRequested", Instance).GetValue(owner, null);
            form.ShowInTaskbar = false;
            form.StartPosition = FormStartPosition.Manual;
            form.WindowState = FormWindowState.Normal;
            form.Location = new Point(-30000, -30000);
            form.Shown += async delegate {
                try {
                    await Exercise(args[0] == "resume", Int32.Parse(args[1]));
                    result = 0;
                } catch (Exception e) {
                    Console.Error.WriteLine(e.GetBaseException().Message);
                } finally {
                    exit.Set();
                }
            };
            Application.Run(form);
        }
        return result;
    }

    static async Task<string> Eval(string expression) {
        var web = form.GetType().GetField("web", Instance).GetValue(form) as Control;
        if (web == null || !web.Visible) return "null";
        return await (Task<string>)web.GetType().GetMethod("ExecuteScriptAsync").Invoke(web, new object[]{expression});
    }

    static async Task WaitFor(string condition, string stage) {
        var start = DateTime.UtcNow;
        while ((DateTime.UtcNow - start).TotalSeconds < 30) {
            if (await Eval("Boolean(" + condition + ")") == "true") return;
            await Task.Delay(150);
        }
        throw new Exception("WebView2 timeout: " + stage);
    }

    static async Task Exercise(bool resume, int port) {
        string query = "document.querySelector";
        if (!resume) {
            await WaitFor(query + "('#initialize-button')?.offsetWidth", "initialize");
            await Eval(query + "('#initialize-button').click()");
            await WaitFor(query + "('#open-settings-button')?.offsetWidth", "open model settings");
            await Eval(query + "('#open-settings-button').click()");
            await WaitFor(query + "('#model-save')?.offsetWidth", "model settings");
            await Eval(@"(() => {
                const get = id => document.getElementById(id);
                get('model-provider').value = 'openai-compatible';
                get('model-base-url').value = 'http://127.0.0.1:" + port + @"/v1';
                get('model-name').value = 'local-fixture';
                get('model-api-key').value = 'synthetic-model-fixture';
                get('model-save').click();
            })()");
        }
        await WaitFor(query + "('#chat-input')?.offsetWidth && " + query + "('#model-setup-note').hidden", "configured chat");
        if (resume) await WaitFor(query + "('#chat-stream').innerText.includes('FIRST-ACK')", "restored reply");
        var text = resume ? "请检索我之前说的颜色偏好。" : "我的颜色偏好是蓝色，编号 BLUE-735。";
        await Eval("(() => {const input = document.getElementById('chat-input'); input.value = '" + text +
            "'; input.dispatchEvent(new Event('input',{bubbles:true})); document.getElementById('chat-send').click();})()");
        await WaitFor(query + "('#chat-stream').innerText.includes('" + (resume ? "RECALL-ACK" : "FIRST-ACK") + "')", "chat reply");
        await Eval(query + "('#apps-tab').click()");
        await WaitFor(query + "('#apps-list[aria-busy=false]')?.innerText.includes('applications') && !document.querySelector('#apps-list button, #apps-list [role=switch]')", "empty application catalog");
        await Eval(query + "('#project-tools-tab').click()");
        await WaitFor(query + "('#project-tools-list[aria-busy=false] .project-tools-empty')?.innerText.includes('publictools')", "empty public tool catalog");
        Console.WriteLine(resume ? "WebView2 resumed with model and history" : "WebView2 initialized, configured and received reply");
    }
}
