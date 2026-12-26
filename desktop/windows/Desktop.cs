using System;
using System.IO;
using System.Drawing;
using System.Diagnostics;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;
using System.Collections.Generic;
using System.Web.Script.Serialization;
using System.Text;
using System.Net;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

internal sealed class Desktop : ClientForm {
    static readonly string Bin = AppDomain.CurrentDomain.BaseDirectory;
    static readonly string Local = Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData);
    readonly string home;
    readonly bool smoke;
    readonly WebView2 web = new WebView2();
    readonly NotifyIcon tray = new NotifyIcon();
    readonly Label loading = new Label();
    readonly EventWaitHandle show;
    Process runtime;
    bool leaving;
    string origin;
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
        Icon=Icon.ExtractAssociatedIcon(Application.ExecutablePath);
        BackColor=Color.FromArgb(9,11,14);
        StartPosition=FormStartPosition.CenterScreen;
        ClientSize=new Size(1240,800); MinimumSize=new Size(800,555);
        web.Dock=DockStyle.Fill; web.DefaultBackgroundColor=BackColor;
        loading.Dock=DockStyle.Fill; loading.ForeColor=Color.WhiteSmoke;
        loading.TextAlign=ContentAlignment.MiddleCenter; loading.Text="潮生   ·   正在连接本机工作台";
        Controls.Add(web); Controls.Add(loading);
        if(!smoke) {
            var menu=new ContextMenuStrip{Font=new Font("Microsoft YaHei UI",10)};
            menu.Items.Add("打开工作台",null,delegate{Restore();});
            menu.Items.Add("网络入口",null,delegate{Restore();Network();});
            menu.Items.Add("退出潮生",null,delegate{leaving=true;Close();});
            tray.Text=Text; tray.Icon=Icon; tray.ContextMenuStrip=menu; tray.Visible=true;
            tray.DoubleClick+=delegate{Restore();};
            var timer=new System.Windows.Forms.Timer{Interval=350};
            timer.Tick+=delegate{if(show.WaitOne(0)) Restore();};
            timer.Start();
            FormClosed+=delegate{ timer.Dispose(); };
        }
        Shown+=async delegate{await Launch();};
        FormClosing+=(sender,e)=>{
            if(!smoke&&!leaving&&e.CloseReason==CloseReason.UserClosing){ e.Cancel=true;Hide(); }
        };
        FormClosed+=delegate{tray.Dispose();web.Dispose();Stop();};
    }
    void Restore(){Show();if(WindowState==FormWindowState.Minimized)WindowState=FormWindowState.Normal;Activate();}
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
                    var x=new JavaScriptSerializer().Deserialize<Dictionary<string,string>>(text);
                    IPAddress ip;int port;
                    var pair=x["address"].Split(':');
                    if(x.Count!=3||pair.Length!=2||!IPAddress.TryParse(pair[0],out ip)||!int.TryParse(pair[1],out port)||port<=0||port>65535||
                       Convert.FromBase64String(x["publicKey"]).Length!=32||Convert.FromBase64String(x["access"]).Length!=32)throw new FormatException();
                    File.WriteAllText(Entry,new JavaScriptSerializer().Serialize(x),new UTF8Encoding(false));
                    if(File.Exists(Entry+".lan"))File.Delete(Entry+".lan");
                    box.Close();
                }catch{label.Text="未能保存。请检查接入码是否完整。";}
            };
            box.Controls.AddRange(new Control[]{label,input,save,clear});box.ShowDialog(this);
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
            }
            var cfg=new ProcessStartInfo(Path.Combine(Bin,"rhyaxon-node.exe"),args);
            cfg.UseShellExecute=false;cfg.CreateNoWindow=true;cfg.WorkingDirectory=home;
            cfg.RedirectStandardInput=cfg.RedirectStandardOutput=cfg.RedirectStandardError=true;
            cfg.StandardErrorEncoding=Encoding.UTF8;
            cfg.EnvironmentVariables["RHYAXON_WINDOW"]="1";
            cfg.EnvironmentVariables["PATH"]=Path.Combine(Bin,@"Tools\git\cmd")+";"+Path.Combine(Bin,@"Tools\node")+";"+Environment.GetEnvironmentVariable("PATH");
            foreach(string name in new[]{"RHYAX_API_KEY","DEEPSEEK_API_KEY","OPENAI_API_KEY","RHYAX_BASE_URL","RHYAX_MODEL"})cfg.EnvironmentVariables.Remove(name);
            runtime=Process.Start(cfg);
            runtime.ErrorDataReceived+=(o,e)=>{if(e.Data!=null)try{File.AppendAllText(Path.Combine(home,"desktop.log"),e.Data+Environment.NewLine);}catch{}};
            runtime.BeginErrorReadLine();
            var ready=runtime.StandardOutput.ReadLineAsync();
            if(await Task.WhenAny(ready,Task.Delay(60000))!=ready||ready.Result==null||!ready.Result.StartsWith("READY http://127.0.0.1:"))
                throw new Exception("工作台启动失败。请检查网络入口和数据目录。\n"+Path.Combine(home,"desktop.log"));
            origin=ready.Result.Substring(6);
            var env=await CoreWebView2Environment.CreateAsync(null,Path.Combine(home,"Window"));
            await web.EnsureCoreWebView2Async(env);
            var core=web.CoreWebView2;
            core.Settings.AreDevToolsEnabled=false;
            core.NewWindowRequested+=(sender,e)=>{e.Handled=true;Uri u;if(Uri.TryCreate(e.Uri,UriKind.Absolute,out u)&&(u.Scheme=="https"||u.Scheme=="http"))Process.Start(new ProcessStartInfo(u.AbsoluteUri){UseShellExecute=true});};
            core.NavigationStarting+=(sender,e)=>{if(!e.Uri.StartsWith(origin,StringComparison.Ordinal))e.Cancel=true;};
            core.WebMessageReceived+=(sender,e)=>{if(e.Source.StartsWith(origin,StringComparison.Ordinal)&&e.WebMessageAsJson=="\"network\"")Network();};
            core.NavigationCompleted+=async (sender,e)=>{
                if(!e.IsSuccess){loading.Text="本机工作台暂时无法打开。";if(smoke)Finish(false);return;}
                loading.Visible=false;
                if(smoke){
                    var capture=Environment.GetEnvironmentVariable("RHYAXON_TEST_CAPTURE");
                    await core.CallDevToolsProtocolMethodAsync("Runtime.evaluate",
                        new JavaScriptSerializer().Serialize(new { expression = "document.fonts.ready.then(()=>true)", awaitPromise = true, returnByValue = true }));
                    await Task.Delay(300);
                    var ok=await core.ExecuteScriptAsync("!!(document.getElementById('join')||document.getElementById('stationOpen')) && [...document.fonts].some(f=>f.family.includes('Rhyaxon SC') && f.status==='loaded')");
                    if(!String.IsNullOrEmpty(capture)){
                        using(var output=File.Create(Path.Combine(capture,"enroll.png")))
                            await core.CapturePreviewAsync(CoreWebView2CapturePreviewImageFormat.Png,output);
                        var metrics=await core.ExecuteScriptAsync("({dpr:devicePixelRatio,width:innerWidth,doc:document.documentElement.scrollWidth,font:getComputedStyle(document.body).fontFamily})");
                        File.WriteAllText(Path.Combine(capture,"metrics.json"),metrics);
                    }
                    Finish(ok=="true");
                }
            };
            core.Navigate(origin);
        }catch(Exception e){
            if(smoke){File.WriteAllText(Path.Combine(home,"failure.log"),e.ToString());Finish(false);return;}
            loading.Text=e.Message+"\n\n右键任务栏托盘中的潮生图标可以更换网络入口或退出。";
        }
    }
    void Finish(bool ok){Environment.ExitCode=ok?0:1;leaving=true;Close();}
    [STAThread] static void Main(string[] args){
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        bool test=args.Length==1&&args[0]=="--self-check";
        bool first;
        string name=@"Local\Rhyaxon.Desktop."+Environment.UserName+(test?Guid.NewGuid().ToString():"");
        using(var signal=new EventWaitHandle(false,EventResetMode.AutoReset,name,out first)){
            if(!first){signal.Set();return;}
            string home=test?Path.Combine(Path.GetTempPath(),"Rhyaxon-Check-"+Guid.NewGuid()):PickProfile();
            if(home==null)return;
            if(test)Environment.ExitCode=1;
            Application.Run(new Desktop(home,test,signal));
        }
    }
}
