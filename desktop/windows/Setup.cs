using System;
using System.IO;
using System.IO.Compression;
using System.Diagnostics;
using System.Linq;
using System.Reflection;
using System.Threading.Tasks;
using System.Windows.Forms;
using Microsoft.Win32;
using System.Drawing;

class Installer : ClientForm {
    const string Key=@"Software\Microsoft\Windows\CurrentVersion\Uninstall\Rhyaxon";
    readonly string root;
    readonly bool test;
    readonly Label message=new Label();
    readonly Button next=new Button();
    readonly ProgressBar bar=new ProgressBar();
    bool busy;
    readonly Image signature;
    protected override void OnPaint(PaintEventArgs e){
        base.OnPaint(e);
        if(signature==null)return;
        e.Graphics.InterpolationMode=System.Drawing.Drawing2D.InterpolationMode.HighQualityBicubic;
        e.Graphics.PixelOffsetMode=System.Drawing.Drawing2D.PixelOffsetMode.HighQuality;
        e.Graphics.DrawImage(signature,new Rectangle(Px(32),Px(30),Px(221),Px(40)));
        using(var line=new Pen(Color.FromArgb(46,50,56)))
            e.Graphics.DrawLine(line,Px(32),Px(178),Px(496),Px(178));
    }
    Installer(bool check) {
        test=check;
        root=check?Path.Combine(Path.GetTempPath(),"Rhyaxon-Installer-Test-"+Guid.NewGuid()):Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"Programs","Rhyaxon");
        Text="安装潮生"; StartPosition=FormStartPosition.CenterScreen;
        FormBorderStyle=FormBorderStyle.FixedDialog; MaximizeBox=false;
        ShowIcon=false;
        BackColor=Color.FromArgb(13,15,18); ForeColor=Color.White;
        ClientSize=new Size(528,266);
        using(var stream=Assembly.GetExecutingAssembly().GetManifestResourceStream("signature.png"))
        using(var original=Image.FromStream(stream))signature=new Bitmap(original);
        FormClosed+=delegate{signature.Dispose();};
        message.Bounds=new Rectangle(32,95,464,78);
        message.ForeColor=Color.FromArgb(209,214,222);
        message.Text="安装到当前账户，保留已有设备、工作区和模型设置。";
        message.Height=32;
        var location=new Label {Bounds=new Rectangle(32,131,464,30),ForeColor=Color.FromArgb(151,161,176),
            Text=check?"隔离环境 · 仅验证安装及启动":@"%LocalAppData%\Programs\Rhyaxon"};
        Controls.Add(location);
        message.AutoEllipsis=true;
        next.Bounds=new Rectangle(348,199,148,42);
        next.Text=Directory.Exists(root)?"更新并打开":"安装并打开";
        next.BackColor=Color.FromArgb(225,231,240);next.ForeColor=Color.FromArgb(16,19,25);next.FlatStyle=FlatStyle.Flat;
        next.FlatAppearance.BorderSize=0;
        next.Cursor=Cursors.Hand;
        AcceptButton=next;
        next.Click+=async delegate{await Install();};
        bar.Bounds=new Rectangle(32,215,278,10);bar.Visible=false;
        Controls.AddRange(new Control[]{message,next,bar});
        FormClosing+=(o,e)=>{if(busy)e.Cancel=true;};
        if(test)Shown+=async delegate{
            var capture=Environment.GetEnvironmentVariable("RHYAXON_TEST_CAPTURE");
            if(!String.IsNullOrEmpty(capture)){
                using(var bitmap=new Bitmap(Width,Height)){
                    DrawToBitmap(bitmap,new Rectangle(Point.Empty,Size));
                    bitmap.Save(Path.Combine(capture,"setup.png"),System.Drawing.Imaging.ImageFormat.Png);
                }
            }
            await Install();
        };
    }
    void Shortcut(string dir,string exe){
        Directory.CreateDirectory(dir);
        dynamic shell=Activator.CreateInstance(Type.GetTypeFromProgID("WScript.Shell"));
        dynamic link=shell.CreateShortcut(Path.Combine(dir,"Rhyaxon 潮生.lnk"));
        link.TargetPath=exe;link.WorkingDirectory=root;link.Description="潮生协作工作台";link.IconLocation=exe+",0";link.Save();
    }
    void Extract(){
        string stage=root+".install-"+Guid.NewGuid().ToString("N");
        Directory.CreateDirectory(stage);
        try{
            using(Stream payload=Assembly.GetExecutingAssembly().GetManifestResourceStream("client.zip"))
            using(ZipArchive zip=new ZipArchive(payload,ZipArchiveMode.Read)){
                int count=0, displayed=-1;
                foreach(ZipArchiveEntry item in zip.Entries){
                    int percent=100*count++/zip.Entries.Count;
                    if(percent!=displayed){
                        displayed=percent;
                        BeginInvoke(new Action(()=>{
                            bar.Style=ProgressBarStyle.Continuous;
                            bar.Value=percent;
                            message.Text="正在安装潮生和内置工具　"+percent+"%";
                        }));
                    }
                    string full=Path.GetFullPath(Path.Combine(stage,item.FullName));
                    if(!full.StartsWith(stage+Path.DirectorySeparatorChar,StringComparison.OrdinalIgnoreCase))throw new InvalidDataException();
                    if(item.Name=="")continue;
                    Directory.CreateDirectory(Path.GetDirectoryName(full));
                    using(Stream src=item.Open())using(var dst=File.Open(full,FileMode.CreateNew,FileAccess.Write))src.CopyTo(dst);
                }
            }
            string backup=stage+".previous";
            if(Directory.Exists(root)){
                if(!File.Exists(Path.Combine(root,"install.manifest")))throw new IOException("安装位置已被其他目录占用，请检查原有目录。");
                Directory.Move(root,backup);
            }
            try {Directory.Move(stage,root);}catch{if(Directory.Exists(backup))Directory.Move(backup,root);throw;}
            if(Directory.Exists(backup))RemovePackage(backup);
        }finally{
            if(Directory.Exists(stage))Directory.Delete(stage,true);
        }
    }
    static void RemovePackage(string dir){
        // Only delete files from our own package manifest. Never remove user data.
        var list=Path.Combine(dir,"install.manifest");
        if(!File.Exists(list))return;
        foreach(string name in File.ReadAllLines(list)){
            if(String.IsNullOrEmpty(name))continue;
            string path=Path.GetFullPath(Path.Combine(dir,name));
            if(!path.StartsWith(dir+Path.DirectorySeparatorChar,StringComparison.OrdinalIgnoreCase))continue;
            if(File.Exists(path))File.Delete(path);
        }
        File.Delete(list);
        foreach(string sub in Directory.GetDirectories(dir,"*",SearchOption.AllDirectories).OrderByDescending(x=>x.Length))
            if(!Directory.EnumerateFileSystemEntries(sub).Any())Directory.Delete(sub);
        if(!Directory.EnumerateFileSystemEntries(dir).Any())Directory.Delete(dir);
    }
    static string[] Menus(){return new[]{Environment.GetFolderPath(Environment.SpecialFolder.DesktopDirectory),Environment.GetFolderPath(Environment.SpecialFolder.Programs)};}
    static void Uninstall(){
        string root=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"Programs","Rhyaxon");
        if(!File.Exists(Path.Combine(root,"install.manifest")))return;
        if(MessageBox.Show("卸载潮生？设备身份、工作区和聊天记录会保留。","潮生",MessageBoxButtons.YesNo)!=DialogResult.Yes)return;
        RemovePackage(root);
        foreach(var menu in Menus())if(!String.IsNullOrEmpty(menu))File.Delete(Path.Combine(menu,"Rhyaxon 潮生.lnk"));
        Registry.CurrentUser.DeleteSubKeyTree(Key,false);
    }
    async Task Install(){
        if(busy)return;
        busy=true;next.Enabled=false;message.Text="正在安装潮生、工程工具与桌面组件…";bar.Style=ProgressBarStyle.Marquee;bar.Visible=true;
        try{
            await Task.Run((Action)Extract);
            bar.Value=100;message.Text="正在打开工作台…";
            string exe=Path.Combine(root,"Rhyaxon.exe");
            if(test){
                var p=Process.Start(exe,"--self-check");
                bool done=await Task.Run(()=>p.WaitForExit(75000));
                Environment.ExitCode=done?p.ExitCode:88;
                if(done&&p.ExitCode==0&&Environment.GetEnvironmentVariable("RHYAXON_TEST_KEEP")!="1")RemovePackage(root);
            }else{
                foreach(var menu in Menus()){
                    // Shell policies may prohibit shortcuts. Keep the installed app usable.
                    try { if(!String.IsNullOrEmpty(menu))Shortcut(menu,exe); }
                    catch(Exception ex) when (ex is UnauthorizedAccessException || ex is IOException ||
                        ex is System.Runtime.InteropServices.COMException || ex is ArgumentException) { }
                }
                string uninstaller=Path.Combine(Path.GetDirectoryName(root),"Rhyaxon-Uninstall.exe");
                File.Copy(exe,uninstaller,true);
                using(var key=Registry.CurrentUser.CreateSubKey(Key)){
                    key.SetValue("DisplayName","Rhyaxon · 潮生");key.SetValue("DisplayVersion",Assembly.GetExecutingAssembly().GetName().Version.ToString(3));
                    key.SetValue("DisplayIcon",exe);key.SetValue("InstallLocation",root);
                    key.SetValue("UninstallString","\""+uninstaller+"\" --uninstall");
                    key.SetValue("NoModify",1);key.SetValue("NoRepair",1);
                }
                Process.Start(exe);
            }
            busy=false;Close();
        }catch(Exception ex){
            if(test)File.WriteAllText(Path.Combine(Path.GetTempPath(),"install-failure.log"),ex.ToString());
            busy=false; next.Enabled=true;next.Text="重新尝试";bar.Visible=false;
            message.Text="安装未完成。若潮生仍在运行，请先从托盘退出。\n"+ex.Message;
            if(test){Environment.ExitCode=2;Close();}
        }
    }
    internal static void Remove(){
        try{Uninstall();}catch(Exception e){MessageBox.Show("请先退出潮生，再重试。\n"+e.Message);}
    }
    [STAThread] static void Main(string[] args){
        Application.SetHighDpiMode(HighDpiMode.PerMonitorV2);
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        bool test=args.Length==1&&args[0]=="--self-check";
        if(test)CheckErrors();
        Application.Run(new Installer(test));
    }
}
