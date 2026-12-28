using System;
using System.IO;
using System.Drawing;
using System.Diagnostics;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using System.Collections.Generic;
using System.Text.Json;
using System.Text;
using System.Net;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

internal sealed class Desktop : DesktopFrame {
    static readonly string Bin = AppDomain.CurrentDomain.BaseDirectory;
    static readonly string Local = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
    readonly string home;
    readonly bool smoke;
    // Resolve WebView2 only inside StartEmbedded. A missing loader or SDK DLL
    // must not prevent the local node and the tray from starting.
    Control embedded;
    readonly NotifyIcon tray = new NotifyIcon();
    readonly Label loading = new Label();
    readonly EventWaitHandle show;
    Process runtime;
    bool leaving, inBrowser;
    Uri origin;
    bool IsLocalPage(string address){
        Uri uri;
        return Uri.TryCreate(address,UriKind.Absolute,out uri) && uri.Scheme==origin.Scheme &&
            uri.Host==origin.Host && uri.Port==origin.Port && uri.UserInfo.Length==0;
    }

    sealed class TrayRenderer : ToolStripProfessionalRenderer {
        public TrayRenderer(){ RoundedEdges=false; }
        protected override void OnRenderToolStripBackground(ToolStripRenderEventArgs e) {
            e.Graphics.Clear(Color.FromArgb(26,27,30));
        }
        protected override void OnRenderToolStripBorder(ToolStripRenderEventArgs e) {
            using var pen=new Pen(Color.FromArgb(58,60,65));
            e.Graphics.DrawRectangle(pen,0,0,e.ToolStrip.Width-1,e.ToolStrip.Height-1);
        }
        protected override void OnRenderMenuItemBackground(ToolStripItemRenderEventArgs e) {
            if(e.Item.Selected){
                using var brush=new SolidBrush(Color.FromArgb(49,51,56));
                e.Graphics.FillRectangle(brush,3,1,e.Item.Width-6,e.Item.Height-2);
            }
        }
        protected override void OnRenderItemText(ToolStripItemTextRenderEventArgs e) {
            e.TextColor=Color.FromArgb(238,239,241);
            base.OnRenderItemText(e);
        }
    }

    // Only discover fixed application locations on the local machine. The
    // web UI receives IDs and cannot submit executables or command lines.
    readonly Dictionary<string,string> viewers=new Dictionary<string,string>();
    void DiscoverViewers() {
        string programs=Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles);
        string localApps=Path.Combine(Local,"Programs");
        void Add(string id,params string[] candidates) {
            foreach(var file in candidates)
                if(File.Exists(file)){viewers.TryAdd(id,file);return;}
        }
        void Editor(string id,string folder,string exe) {
            var key=@"\SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\"+exe;
            var paths=new List<string>{Path.Combine(localApps,folder,exe),Path.Combine(programs,folder,exe)};
            foreach(var hive in new[]{"HKEY_CURRENT_USER","HKEY_LOCAL_MACHINE"}){
                var path=(Microsoft.Win32.Registry.GetValue(hive+key,"",null) as string)?.Trim('"');
                if(!string.IsNullOrEmpty(path)&&Path.IsPathFullyQualified(path)&&!path.StartsWith(@"\\")&&
                   string.Equals(Path.GetFileName(path),exe,StringComparison.OrdinalIgnoreCase))paths.Add(path);
            }
            Add(id,paths.ToArray());
        }
        Editor("code","Microsoft VS Code","Code.exe");
        Editor("cursor","cursor","Cursor.exe");
        Editor("zed","Zed","Zed.exe");
        foreach(var root in new[]{Path.Combine(programs,"JetBrains"),localApps}){
            try{
                if(!Directory.Exists(root))continue;
                foreach(var dir in Directory.EnumerateDirectories(root,"IntelliJ IDEA*"))Add("idea",Path.Combine(dir,"bin","idea64.exe"));
                foreach(var dir in Directory.EnumerateDirectories(root,"PyCharm*"))Add("pycharm",Path.Combine(dir,"bin","pycharm64.exe"));
            }catch(IOException){}catch(UnauthorizedAccessException){}
        }
        Add("notepad",Path.Combine(Environment.SystemDirectory,"notepad.exe"));
        Add("terminal",Path.Combine(Local,"Microsoft","WindowsApps","wt.exe"),Path.Combine(Environment.SystemDirectory,"cmd.exe"));
        using var wsl=Microsoft.Win32.Registry.CurrentUser.OpenSubKey(@"Software\Microsoft\Windows\CurrentVersion\Lxss");
        if(wsl?.GetValue("DefaultDistribution")!=null)Add("wsl",Path.Combine(Environment.SystemDirectory,"wsl.exe"));
    }

    void PickWorkspace(CoreWebView2 core, string initial) {
        if(leaving||!IsLocalPage(core.Source))return;
        using var dialog=new FolderBrowserDialog{Description="选择潮生工作目录",UseDescriptionForTitle=true,ShowNewFolderButton=true};
        if(Path.IsPathFullyQualified(initial)&&!initial.StartsWith(@"\\")&&Directory.Exists(initial))dialog.InitialDirectory=initial;
        if(dialog.ShowDialog(this)==DialogResult.OK && !leaving && IsLocalPage(core.Source))
            core.PostWebMessageAsJson(JsonSerializer.Serialize(new {type="workspace-picked",path=dialog.SelectedPath}));
    }

    static void ChooseViewer(string path){
        var start=new ProcessStartInfo(Path.Combine(Environment.SystemDirectory,"rundll32.exe")){UseShellExecute=false};
        start.ArgumentList.Add("shell32.dll,OpenAs_RunDLL");
        start.ArgumentList.Add(path);
        Process.Start(start);
    }
    void OpenInViewer(string path,string app) {
        if(app=="choose"){ChooseViewer(path);return;}
        if(app=="default"){
            switch(Path.GetExtension(path).ToLowerInvariant()){
            case ".html": case ".htm": case ".pdf": case ".png": case ".jpg": case ".jpeg": case ".webp":
            case ".md": case ".markdown": case ".txt": case ".csv": case ".json": case ".css":
            case ".docx": case ".xlsx": case ".pptx": case ".svg": case ".mp4": case ".mp3": case ".gif":
                try{ Process.Start(new ProcessStartInfo(path){UseShellExecute=true});return; }
                catch(System.ComponentModel.Win32Exception){ChooseViewer(path);return;}
            default: ChooseViewer(path); return; // never execute a script on preview
            }
        }
        if(!viewers.TryGetValue(app,out var exe))return;
        string dir=Path.GetDirectoryName(path);
        var start=new ProcessStartInfo(exe){UseShellExecute=false};
        if(app=="terminal"||app=="wsl"){
            if(app=="terminal"&&Path.GetFileName(exe)=="cmd.exe"){
                start.WorkingDirectory=dir;start.ArgumentList.Add("/d");
            }else {
                start.ArgumentList.Add(app=="terminal"?"-d":"--cd");
                start.ArgumentList.Add(dir);
            }
        }else start.ArgumentList.Add(path);
        Process.Start(start);
    }

    // Only IDs from the recorded delivery set are accepted from the workbench.
    void ShowOutput(string id,bool open,string app="default"){
        try{
            using var state=JsonDocument.Parse(File.ReadAllBytes(Path.Combine(home,"state.json")));
            var root=state.RootElement;
            string workspace=root.GetProperty("workspace").GetString();
            foreach(var d in root.GetProperty("deliveries").EnumerateArray()){
                if(d.GetProperty("id").GetString()!=id || d.GetProperty("root").GetString()!=workspace)continue;
                string path=Path.GetFullPath(d.GetProperty("path").GetString(),workspace);
                if(path.StartsWith(@"\\") || !File.Exists(path))break;
                string windows=Environment.GetFolderPath(Environment.SpecialFolder.Windows);
                if(!open){
                    Process.Start(new ProcessStartInfo(Path.Combine(windows,"explorer.exe"),"/select,\""+path+"\""){UseShellExecute=false});
                    return;
                }
                using(var f=File.OpenRead(path)){
                    string hash=Convert.ToHexString(System.Security.Cryptography.SHA256.HashData(f));
                    if(!hash.Equals(d.GetProperty("digest").GetString(),StringComparison.OrdinalIgnoreCase))break;
                }
                OpenInViewer(path,app);
                return;
            }
            tray.ShowBalloonTip(4500,"潮生","原文件已修改或移动，请在所在目录核对。",ToolTipIcon.Info);
        }catch(Exception){tray.ShowBalloonTip(4500,"潮生","无法打开，请核对成果页中的文件位置。",ToolTipIcon.Warning);}
    }
    static Uri LocalOrigin(string line){
        const string prefix="READY http://127.0.0.1:";
        int port;
        if(line==null || !line.StartsWith(prefix,StringComparison.Ordinal) || line.Length<=prefix.Length+1 ||
           !int.TryParse(line.Substring(prefix.Length,line.Length-prefix.Length-1),out port) ||
           port<1 || port>65535 || line!=prefix+port+"/")return null;
        return new Uri(line.Substring(6));
    }
    static string Q(string s) { return "\"" + s + "\""; }
    static string PickProfile() {
        string standard = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData), "Rhyaxon");
        string pref = Path.Combine(Local, "Rhyaxon", "desktop-profile");
        var roots = new List<string> { standard };
        foreach (char role in "ABCD") {
            string path = Path.Combine(Local,"Rhyaxon","Tonight","Lab",role.ToString(),"campus");
            if (File.Exists(Path.Combine(path,"state.json.network","identity.json"))) roots.Add(path);
        }
        if (File.Exists(pref)) {
            string selected = File.ReadAllText(pref);
            if (roots.Contains(selected)) return selected;
        }
        if (roots.Count == 1 || File.Exists(Path.Combine(standard,"state.json.network","identity.json"))) return standard;
        string active = roots.Count==2 ? roots[1] : standard;
        if (roots.Count>2) using(var box=new ClientForm()) {
            box.Text="潮生 · 选择已有设备";
            box.ClientSize=new Size(430,125);
            box.StartPosition=FormStartPosition.CenterScreen;
            var combo=new ComboBox {Left=14,Top=13,Width=400,DropDownStyle=ComboBoxStyle.DropDownList};
            foreach(string d in roots) combo.Items.Add(d==standard?"新设备":"沿用设备 "+Directory.GetParent(d).Name);
            combo.SelectedIndex=0;
            var go=new Button{Text="继续",DialogResult=DialogResult.OK,Left=300,Top=68,Width=110,Height=32};
            box.Controls.Add(combo); box.Controls.Add(go);
            if(box.ShowDialog()!=DialogResult.OK) return null;
            active=roots[combo.SelectedIndex];
        }
        Directory.CreateDirectory(Path.GetDirectoryName(pref));
        File.WriteAllText(pref,active);
        return active;
    }
    Desktop(string path, bool probe, EventWaitHandle signal) {
        home=path; smoke=probe; show=signal;
        Directory.CreateDirectory(home);
        Text="Rhyaxon · 潮生";
        BackColor=Color.FromArgb(12,13,14);
        StartPosition=FormStartPosition.CenterScreen;
        ClientSize=new Size(1240,800); MinimumSize=new Size(800,555);
        loading.Dock=DockStyle.Fill; loading.ForeColor=Color.WhiteSmoke;
        loading.TextAlign=ContentAlignment.MiddleCenter; loading.Text="潮生   ·   正在连接本机工作台";
        Controls.Add(loading);
        if(!smoke) {
            var menu=new ContextMenuStrip{Font=new Font("Microsoft YaHei UI",10),ShowImageMargin=false,
                BackColor=Color.FromArgb(26,27,30),ForeColor=Color.WhiteSmoke,Renderer=new TrayRenderer(),Padding=new Padding(4,5,4,5)};
            menu.ItemAdded+=(s,e)=>e.Item.Padding=new Padding(12,7,12,7);
            menu.Items.Add("打开工作台",null,delegate{Restore();});
            menu.Items.Add("网络入口",null,delegate{if(!inBrowser)Restore();Network();});
            menu.Items.Add("退出潮生",null,delegate{leaving=true;Close();});
            tray.Text=Text; tray.ContextMenuStrip=menu;
            Icon trayIcon=null;
            Load+=delegate{tray.Icon=trayIcon=BrandIcon(16);tray.Visible=true;};
            tray.DoubleClick+=delegate{Restore();};
            var timer=new System.Windows.Forms.Timer{Interval=350};
            timer.Tick+=delegate{if(show.WaitOne(0)) Restore();};
            timer.Start();
            FormClosed+=delegate{timer.Dispose();tray.Visible=false;if(trayIcon!=null)trayIcon.Dispose();};
        }
        Shown+=async delegate{await Launch();};
        FormClosing+=(sender,e)=>{
            if(!smoke&&!leaving&&e.CloseReason==CloseReason.UserClosing){ e.Cancel=true;Hide(); }
        };
        FormClosed+=delegate{leaving=true;tray.Dispose();Stop();};
    }
    void Restore(){
        if(inBrowser){OpenBrowser();return;}
        Show();if(WindowState==FormWindowState.Minimized)WindowState=FormWindowState.Normal;Activate();
    }
    void Stop(){
        var p=runtime; runtime=null;
        if(p==null)return;
        try{if(!p.HasExited){p.StandardInput.Close();p.WaitForExit(6000);}}catch(IOException){}
        p.Dispose();
    }
    string Entry { get {return Path.Combine(home,"desktop-network");} }
    void Network(){
        using(var box=new ClientForm()){
            box.Text="潮生 · 网络入口";box.StartPosition=FormStartPosition.CenterParent;
            box.ClientSize=new Size(520,172);
            var label=new Label{Top=13,Left=15,Width=490,Height=49,Text=(File.Exists(Entry)?"已接入灯塔":"使用局域网发现")+"。异网连接可直接粘贴灯塔接入码。更改在下次启动时生效。"};
            var input=new TextBox{Top=67,Left=15,Width=490,UseSystemPasswordChar=true,MaxLength=2048};
            var save=new Button{Text="保存接入码",Left=374,Top=114,Width=130,Height=36};
            var clear=new Button{Text="仅使用局域网",Left=15,Top=114,Width=145,Height=36};
            clear.Click+=delegate{if(File.Exists(Entry))File.Delete(Entry);File.WriteAllText(Entry+".lan","");box.Close();};
            save.Click+=delegate{
                try{
                    string text=input.Text.Trim();
                    if(text.StartsWith("rhyaxon:"))text=Encoding.UTF8.GetString(Convert.FromBase64String(text.Substring(8)));
                    var x=JsonSerializer.Deserialize<Dictionary<string,string>>(text);
                    IPAddress ip;int port;
                    var pair=x["address"].Split(':');
                    if(x.Count!=3||pair.Length!=2||!IPAddress.TryParse(pair[0],out ip)||!int.TryParse(pair[1],out port)||port<=0||port>65535||
                       Convert.FromBase64String(x["publicKey"]).Length!=32||Convert.FromBase64String(x["access"]).Length!=32)throw new FormatException();
                    File.WriteAllText(Entry,JsonSerializer.Serialize(x),new UTF8Encoding(false));
                    if(File.Exists(Entry+".lan"))File.Delete(Entry+".lan");
                    box.Close();
                }catch{label.Text="未能保存。请检查接入码是否完整。";}
            };
            box.Controls.AddRange(new Control[]{label,input,save,clear});
            if(inBrowser){box.StartPosition=FormStartPosition.CenterScreen;box.ShowDialog();}
            else box.ShowDialog(this);
        }
    }
    async Task Launch(){
        try{
            if(!smoke && File.Exists(Path.Combine(Bin,"team-entry"))&&!File.Exists(Entry)&&!File.Exists(Entry+".lan"))
                File.Copy(Path.Combine(Bin,"team-entry"),Entry);
            string legacy=Path.Combine(home,"Bin","rhyaxon.exe");
            if(!smoke)foreach(var p in Process.GetProcessesByName("rhyaxon")){
                if(p.Id==Process.GetCurrentProcess().Id)continue;
                string exe=null;try{exe=p.MainModule.FileName;}catch{}finally{p.Dispose();}
                if(string.Equals(exe,legacy,StringComparison.OrdinalIgnoreCase))
                    throw new Exception("同一设备的旧版工作台仍在运行。请等任务结束后退出旧版，再打开潮生。");
            }
            string args="-node auto -port 0 -state "+Q(Path.Combine(home,"state.json"));
            if(smoke) {
                string dir=Path.Combine(home,"Workspace");Directory.CreateDirectory(dir);
                args+=" -workspace "+Q(dir);
            }
            if(!smoke){
                args+=" -mesh-udp 0.0.0.0:0 -mesh-udp6 [::]:0 -mesh-discovery 239.255.48.31:47832";
                if(File.Exists(Entry))args+=" -mesh-lighthouse "+Q(Entry);
                else args+=" -mesh-listen lan";
            }
            var cfg=new ProcessStartInfo(Path.Combine(Bin,"rhyaxon-node.exe"),args);
            cfg.UseShellExecute=false;cfg.CreateNoWindow=true;cfg.WorkingDirectory=home;
            cfg.RedirectStandardInput=cfg.RedirectStandardOutput=cfg.RedirectStandardError=true;
            cfg.StandardErrorEncoding=Encoding.UTF8;
            cfg.EnvironmentVariables["RHYAXON_WINDOW"]="1";
            cfg.EnvironmentVariables["PATH"]=String.Join(";",new[]{
                Path.Combine(Bin,@"Tools\git\cmd"),Path.Combine(Bin,@"Tools\node"),
                Path.Combine(Bin,@"Tools\go\bin"),Path.Combine(Bin,@"Tools\python"),
                Environment.GetEnvironmentVariable("PATH")
            });
            foreach(string name in new[]{"GOROOT","GOENV","GOFLAGS","GOTOOLCHAIN","PYTHONHOME","PYTHONPATH","NODE_OPTIONS","NODE_PATH"})
                cfg.EnvironmentVariables.Remove(name);
            foreach(string name in new[]{"RHYAX_API_KEY","DEEPSEEK_API_KEY","OPENAI_API_KEY","RHYAX_BASE_URL","RHYAX_MODEL"})cfg.EnvironmentVariables.Remove(name);
            runtime=Process.Start(cfg);
            runtime.ErrorDataReceived+=(o,e)=>{if(e.Data!=null)try{File.AppendAllText(Path.Combine(home,"desktop.log"),e.Data+Environment.NewLine);}catch{}};
            runtime.BeginErrorReadLine();
            var ready=runtime.StandardOutput.ReadLineAsync();
            if(await Task.WhenAny(ready,Task.Delay(60000))!=ready || (origin=LocalOrigin(ready.Result))==null)
                throw new Exception("工作台启动失败。请检查网络入口和数据目录。\n"+Path.Combine(home,"desktop.log"));
            if(leaving)return;
            string fallbackReason="WebView2 timeout";
            try{
                var start=StartEmbedded();
                if(await Task.WhenAny(start,Task.Delay(20000))==start){await start;return;}
            }catch(Exception ex){fallbackReason=ex.GetType().Name;}
            await BrowserFallback(fallbackReason);
        }catch(Exception e){
            if(leaving)return;
            if(smoke){File.WriteAllText(Path.Combine(home,"failure.log"),e.ToString());Finish(false);return;}
            loading.Text=e.Message+"\n\n右键任务栏托盘中的潮生图标可以更换网络入口或退出。";
        }
    }
    async Task StartEmbedded(){
        var env=await CoreWebView2Environment.CreateAsync(null,Path.Combine(home,"Window"));
        if(inBrowser||leaving)return;
        var web=new WebView2{Dock=DockStyle.Fill,DefaultBackgroundColor=BackColor};
        embedded=web;Controls.Add(web);
        await web.EnsureCoreWebView2Async(env);
        if(inBrowser||leaving)return;
        var core=web.CoreWebView2;
        // WebView2 rasterizes at the monitor DPI. No extra CSS or bitmap zoom.
        web.ZoomFactor=1.0;
        core.Settings.AreDevToolsEnabled=false;
        core.NewWindowRequested+=(sender,e)=>{
            e.Handled=true;
            Uri u;
            if(smoke||!e.IsUserInitiated||!Uri.TryCreate(e.Uri,UriKind.Absolute,out u)||
               (u.Scheme!="https"&&u.Scheme!="http"))return;
            try{Process.Start(new ProcessStartInfo(u.AbsoluteUri){UseShellExecute=true});}
            catch(System.ComponentModel.Win32Exception){tray.ShowBalloonTip(4500,"潮生","请检查默认浏览器设置。",ToolTipIcon.Info);}
        };
        core.NavigationStarting+=(sender,e)=>{if(!IsLocalPage(e.Uri))e.Cancel=true;};
        core.WebMessageReceived+=(sender,e)=>{
            if(!IsLocalPage(e.Source) || new Uri(e.Source).AbsolutePath!="/" || !e.WebMessageAsJson.StartsWith("\""))return;
            var message=e.TryGetWebMessageAsString();
            if(message=="network")Network();
            else if(message.StartsWith("choose-workspace:"))BeginInvoke(new Action(()=>PickWorkspace(core,message.Substring("choose-workspace:".Length))));
            else if(message=="list-viewers"){
                try{DiscoverViewers();}catch(System.Security.SecurityException){}catch(UnauthorizedAccessException){}
                core.PostWebMessageAsJson(JsonSerializer.Serialize(new {type="viewers",apps=viewers.Keys}));
            }
            else if(message.StartsWith("open-with:")){
                var parts=message.Split(':',3);
                if(parts.Length==3)ShowOutput(parts[2],true,parts[1]);
            }
            else if(message.StartsWith("open-output:"))ShowOutput(message.Substring(12),true);
            else if(message.StartsWith("locate-output:"))ShowOutput(message.Substring(14),false);
        };
        await UseHeader(core,origin);
        if(inBrowser||leaving)return;
        var loaded=new TaskCompletionSource<bool>(TaskCreationOptions.RunContinuationsAsynchronously);
        core.ProcessFailed+=(sender,e)=>{
            var kind=e.ProcessFailedKind;
            if(!leaving&&!inBrowser&&(kind==CoreWebView2ProcessFailedKind.BrowserProcessExited||kind==CoreWebView2ProcessFailedKind.RenderProcessExited))
                BeginInvoke(new Action(async delegate{await BrowserFallback(kind.ToString());}));
        };
        core.NavigationCompleted+=(sender,e)=>{
            if(!e.IsSuccess){
                if(!loaded.Task.IsCompleted)loaded.TrySetException(new IOException("WebView2 navigation failed"));
                return;
            }
            loading.Visible=false;
            loaded.TrySetResult(true);
        };
        core.Navigate(origin.AbsoluteUri);
        await loaded.Task;
        if(smoke&&!leaving&&!inBrowser){
            try{
                var capture=Environment.GetEnvironmentVariable("RHYAXON_TEST_CAPTURE");
                await core.CallDevToolsProtocolMethodAsync("Runtime.evaluate",
                    JsonSerializer.Serialize(new { expression = "document.fonts.ready.then(()=>true)", awaitPromise = true, returnByValue = true }));
                await Task.Delay(300);
                var ok=await core.ExecuteScriptAsync("!!(document.getElementById('join')||document.getElementById('stationOpen')) && [...document.fonts].some(f=>f.family.includes('Rhyaxon SC') && f.status==='loaded')");
                if(!String.IsNullOrEmpty(capture)){
                    using(var output=File.Create(Path.Combine(capture,"enroll.png")))
                        await core.CapturePreviewAsync(CoreWebView2CapturePreviewImageFormat.Png,output);
                    var metrics=await core.ExecuteScriptAsync("({dpr:devicePixelRatio,width:innerWidth,doc:document.documentElement.scrollWidth,font:getComputedStyle(document.body).fontFamily})");
                    File.WriteAllText(Path.Combine(capture,"metrics.json"),metrics);
                }
                Finish(ok=="true"&&Environment.GetEnvironmentVariable("RHYAXON_TEST_EXPECT")!="browser");
            }catch(Exception e){
                if(!leaving&&!inBrowser){File.WriteAllText(Path.Combine(home,"failure.log"),e.ToString());Finish(false);}
            }
        }
    }
    // The browser uses the same loopback server and profile. Keep stdin open
    // until the user exits from the tray, including after a WebView crash.
    async Task BrowserFallback(string reason){
        if(inBrowser||leaving)return;
        inBrowser=true;
        Hide();
        if(embedded!=null){embedded.Dispose();embedded=null;}
        if(smoke){
            try{
                await Task.Run((Action)ProbeBrowser);
                var capture=Environment.GetEnvironmentVariable("RHYAXON_TEST_CAPTURE");
                if(!String.IsNullOrEmpty(capture))
                    File.WriteAllText(Path.Combine(capture,"fallback.json"),JsonSerializer.Serialize(new {mode="browser",reason,loopback=true}));
                Finish(Environment.GetEnvironmentVariable("RHYAXON_TEST_EXPECT")!="embedded");
            }catch(Exception e){File.WriteAllText(Path.Combine(home,"failure.log"),e.ToString());Finish(false);}
            return;
        }
        tray.Text="潮生 · 浏览器模式";
        var menu=tray.ContextMenuStrip;
        menu.Items[0].Text="在浏览器打开工作台";
        string setup=Path.Combine(Bin,"WebView2Setup.exe");
        bool repair=File.Exists(setup);
        if(repair){
            var fix=new ToolStripMenuItem("修复桌面窗口");
            menu.Items.Insert(1,fix);
            fix.Click+=async delegate{
                fix.Enabled=false;
                bool ok=false;
                try{
                    using(var p=Process.Start(new ProcessStartInfo(setup,"/silent /install"){UseShellExecute=false})){
                        await Task.Run((Action)p.WaitForExit);
                        ok=p.ExitCode==0;
                    }
                }catch(System.ComponentModel.Win32Exception){}
                if(leaving)return;
                fix.Enabled=!ok;
                tray.ShowBalloonTip(6500,"潮生",ok?"桌面组件已安装。任务结束后请退出并重新打开潮生。":"未能修复桌面组件，仍可使用浏览器工作台。",ToolTipIcon.Info);
            };
        }
        tray.ShowBalloonTip(6500,"潮生 · 已切换到浏览器","工作台继续在本机运行。右键此图标可重新打开"+(repair?"、修复桌面窗口":"")+"或退出。",ToolTipIcon.Info);
        OpenBrowser();
    }
    void OpenBrowser(){
        if(smoke||leaving||origin==null)return;
        if(runtime==null||runtime.HasExited){
            MessageBox.Show("本机工作台已停止。请从托盘退出潮生后重新打开。","潮生");
            return;
        }
        try{Process.Start(new ProcessStartInfo(origin.AbsoluteUri){UseShellExecute=true});}
        catch(System.ComponentModel.Win32Exception){
            using(var box=new ClientForm()){
                box.Text="潮生 · 打开本机工作台";box.StartPosition=FormStartPosition.CenterScreen;
                box.ClientSize=new Size(460,128);
                box.Controls.Add(new Label{Left=16,Top=16,Width=430,Height=48,Text="未能打开默认浏览器。请复制下方地址到本机浏览器。\n工作台会在托盘中继续运行。"});
                box.Controls.Add(new TextBox{Left=16,Top=76,Width=428,ReadOnly=true,Text=origin.AbsoluteUri});
                box.ShowDialog();
            }
        }
    }
    void ProbeBrowser(){
        string html=LocalAsset("/");
        if(!html.Contains("id=\"join\"")||!html.Contains("/enroll.js")||LocalAsset("/enroll.js").Length==0)
            throw new InvalidDataException("Local enrollment page missing");
    }
    string LocalAsset(string path){
        using(var client=new System.Net.Http.HttpClient(new System.Net.Http.HttpClientHandler{AllowAutoRedirect=false,UseProxy=false})){
            client.Timeout=TimeSpan.FromSeconds(5);
            return client.GetStringAsync(new Uri(origin,path)).GetAwaiter().GetResult();
        }
    }
    void Finish(bool ok){Environment.ExitCode=ok?0:1;leaving=true;Close();}
    [STAThread] static void Main(string[] args){
        Application.SetHighDpiMode(HighDpiMode.PerMonitorV2);
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        if(args.Length==1&&args[0]=="--uninstall"){Installer.Remove();return;}
        bool test=args.Length==1&&args[0]=="--self-check";
        bool first;
        string name=@"Local\Rhyaxon.Desktop."+Environment.UserName+(test?Guid.NewGuid().ToString():"");
        using(var signal=new EventWaitHandle(false,EventResetMode.AutoReset,name,out first)){
            if(!first){signal.Set();return;}
            string home=test?Path.Combine(Path.GetTempPath(),"Rhyaxon-Check-"+Guid.NewGuid()):PickProfile();
            if(home==null)return;
            if(test)CheckErrors();
            Application.Run(new Desktop(home,test,signal));
        }
    }
}
