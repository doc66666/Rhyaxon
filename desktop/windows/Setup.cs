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
    static string DefaultDir => Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"Programs","Rhyaxon");
    static string Uninstaller => Path.Combine(Path.GetDirectoryName(DefaultDir),"Rhyaxon-Uninstall.exe");
    static bool Same(string a,string b) => String.Equals(a,b,StringComparison.OrdinalIgnoreCase);
    static string Existing(){
        using(var key=Registry.CurrentUser.OpenSubKey(Key)){
            string path=key?.GetValue("InstallLocation") as string;
            return !String.IsNullOrEmpty(path)&&Path.IsPathFullyQualified(path)&&Same(Path.GetFileName(path),"Rhyaxon")
                ?Path.GetFullPath(path):DefaultDir;
        }
    }
    static void CheckClosed(){
        System.Threading.EventWaitHandle signal;
        if(System.Threading.EventWaitHandle.TryOpenExisting(@"Local\Rhyaxon.Desktop."+Environment.UserName,out signal)){
            signal.Dispose();
            throw new IOException("请先右击系统托盘里的潮生图标，选择退出，再重试。");
        }
    }
    static bool Installed(string path)=>File.Exists(Path.Combine(path,"install.manifest"));
    static void SafeFolder(string dir){
        for(var d=new DirectoryInfo(dir);d!=null;d=d.Parent){
            if(d.Exists && d.Attributes.HasFlag(FileAttributes.ReparsePoint))throw new IOException("请选择真实文件夹，不能使用目录链接。");
        }
    }
    readonly string original;
    string root;
    readonly Label location=new Label();
    readonly Button browse=new Button(),remove=new Button(),repair=new Button();
    void ChooseFolder(){
        using(var dialog=new FolderBrowserDialog{Description="选择安装位置，将在所选文件夹内安装到 Rhyaxon 目录",UseDescriptionForTitle=true,InitialDirectory=Path.GetDirectoryName(root)}){
            if(dialog.ShowDialog(this)!=DialogResult.OK)return;
            try{
                string path=Path.TrimEndingDirectorySeparator(Path.GetFullPath(dialog.SelectedPath));
                if(!Same(Path.GetFileName(path),"Rhyaxon"))path=Path.Combine(path,"Rhyaxon");
                SafeFolder(path);
                if(path.StartsWith(@"\\") || path.StartsWith(original+Path.DirectorySeparatorChar,StringComparison.OrdinalIgnoreCase) || original.StartsWith(path+Path.DirectorySeparatorChar,StringComparison.OrdinalIgnoreCase))
                    throw new IOException("请使用独立的本机安装位置。");
                if(!Same(path,original) && Directory.Exists(path)&&Directory.EnumerateFileSystemEntries(path).Any())throw new IOException("目标目录不为空，请另选位置。");
                root=path;
                location.Text=root;
                bool moving=Installed(original)&&!Same(original,root);
                next.Text=moving?"迁移并更新":Installed(original)?"更新并打开":"安装并打开";
                repair.Visible=Installed(original)&&!moving;
                message.Text=moving?"更新成功后移除旧版程序，保留工作区和个人设置。":"设备身份、工作区和聊天记录将保留。";
            }catch(Exception ex){MessageBox.Show(this,ex.Message,"更改位置");}
        }
    }
    static void Style(Button b,bool primary=false){
        b.BackColor=primary?Color.FromArgb(236,236,236):Color.FromArgb(33,34,36);
        b.ForeColor=primary?Color.FromArgb(17,18,19):Color.WhiteSmoke;
        b.FlatStyle=FlatStyle.Flat;b.FlatAppearance.BorderSize=0;b.Cursor=Cursors.Hand;
    }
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
    }
    Installer(bool check) {
        test=check;
        original=root=check?Path.Combine(Path.GetTempPath(),"Rhyaxon-Installer-Test-"+Guid.NewGuid(),"自定义位置","Rhyaxon"):Existing();
        Text=Installed(original)?"管理潮生":"安装潮生"; StartPosition=FormStartPosition.CenterScreen;
        FormBorderStyle=FormBorderStyle.FixedDialog; MaximizeBox=false;
        ShowIcon=false;
        BackColor=Color.FromArgb(13,15,18); ForeColor=Color.White;
        ClientSize=new Size(566,304);
        using(var stream=Assembly.GetExecutingAssembly().GetManifestResourceStream("signature.png"))
        using(var original=Image.FromStream(stream))signature=new Bitmap(original);
        FormClosed+=delegate{signature.Dispose();};
        message.Bounds=new Rectangle(32,89,502,50);
        message.ForeColor=Color.Gainsboro;
        message.Text=Installed(original)?"已安装潮生。更新或修复会保留个人设置和工作区。":"安装到当前账户，可更改位置。工作区与程序分开存放。";
        location.Bounds=new Rectangle(32,151,378,35);
        location.AutoEllipsis=true;location.TextAlign=ContentAlignment.MiddleLeft;
        location.ForeColor=Color.Silver;location.Text=root;
        browse.Bounds=new Rectangle(420,149,114,38);browse.Text="更改位置";Style(browse);
        browse.Click+=delegate{ChooseFolder();};
        remove.Bounds=new Rectangle(32,228,82,42);remove.Text="卸载";Style(remove);
        remove.Visible=Installed(original);
        remove.Click+=delegate{try{if(Uninstall())Close();}catch(Exception ex){MessageBox.Show(this,ex.Message,"卸载潮生");}};
        repair.Bounds=new Rectangle(125,228,82,42);repair.Text="修复";Style(repair);
        repair.Visible=Installed(original);repair.Click+=async delegate{await Install(false);};
        next.Bounds=new Rectangle(386,228,148,42);Style(next,true);
        next.Text=Installed(original)?"更新并打开":"安装并打开";
        AcceptButton=next;
        next.Click+=async delegate{await Install();};
        bar.Bounds=new Rectangle(32,204,502,6);bar.Visible=false;
        Controls.AddRange(new Control[]{message,location,browse,remove,repair,next,bar});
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
    string backup;
    void Extract(){
        SafeFolder(root);
        if(!Same(root,original) && Directory.Exists(root) && Directory.EnumerateFileSystemEntries(root).Any())throw new IOException("安装目录已被占用。");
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
            backup=stage+".previous";
            if(Directory.Exists(root)){
                if(!Installed(root) && Directory.EnumerateFileSystemEntries(root).Any())throw new IOException("安装位置已被其他目录占用，请检查原有目录。");
                Directory.Move(root,backup);
            }
            try {Directory.Move(stage,root);}catch{if(Directory.Exists(backup))Directory.Move(backup,root);throw;}

        }finally{
            if(Directory.Exists(stage))Directory.Delete(stage,true);
        }
    }
    static void RemovePackage(string dir){
        // Only delete files from our own package manifest. Never remove user data.
        SafeFolder(dir);
        var list=Path.Combine(dir,"install.manifest");
        if(!File.Exists(list))return;
        var dirs=new System.Collections.Generic.HashSet<string>(StringComparer.OrdinalIgnoreCase);
        foreach(string name in File.ReadAllLines(list)){
            if(String.IsNullOrEmpty(name))continue;
            string path=Path.GetFullPath(Path.Combine(dir,name));
            if(!path.StartsWith(dir+Path.DirectorySeparatorChar,StringComparison.OrdinalIgnoreCase))continue;
            string parent=Path.GetDirectoryName(path);
            while(!Same(parent,dir)&&dirs.Add(parent)){
                if(Directory.Exists(parent)&&File.GetAttributes(parent).HasFlag(FileAttributes.ReparsePoint))throw new IOException("程序目录中存在链接，已停止清理。");
                parent=Path.GetDirectoryName(parent);
            }
            if(File.Exists(path))File.Delete(path);
        }
        File.Delete(list);
        foreach(string sub in dirs.OrderByDescending(x=>x.Length))
            if(Directory.Exists(sub)&&!Directory.EnumerateFileSystemEntries(sub).Any())Directory.Delete(sub);
        if(!Directory.EnumerateFileSystemEntries(dir).Any())Directory.Delete(dir);
    }
    static string[] Menus(){return new[]{Environment.GetFolderPath(Environment.SpecialFolder.DesktopDirectory),Environment.GetFolderPath(Environment.SpecialFolder.Programs)};}
    static string Profile(){
        string home=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData),"Rhyaxon");
        string local=Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),"Rhyaxon");
        string pref=Path.Combine(local,"desktop-profile");
        if(File.Exists(pref)){
            string active=File.ReadAllText(pref);
            foreach(char role in "ABCD"){
                var candidate=Path.Combine(local,"Tonight","Lab",role.ToString(),"campus");
                if(Same(active,candidate))return candidate;
            }
        }
        return home;
    }
    static void ClearProfile(string home){
        SafeFolder(home);
        // Never traverse a user workspace, other local profiles or arbitrary siblings.
        foreach(string name in new[]{"state.json","state.json.days","state.json.pool.git","state.json.network","state.json.media","state.json.provider","state.json.phones","state.json.extensions","state.json.lab07.json","desktop.log","desktop-network","Window"}){
            string item=Path.Combine(home,name);
            if(Directory.Exists(item)){
                SafeFolder(item);
                Directory.Delete(item,true);
            }else if(File.Exists(item))File.Delete(item);
        }
    }
    static bool Uninstall(){
        CheckClosed();
        string root=Existing();
        if(!Installed(root))throw new IOException("没有找到安装清单，请先修复安装。");
        string profile=Profile();
        using var prompt=new ClientForm {Text="卸载潮生",ClientSize=new Size(510,216),StartPosition=FormStartPosition.CenterScreen,FormBorderStyle=FormBorderStyle.FixedDialog,MaximizeBox=false,MinimizeBox=false,BackColor=Color.FromArgb(17,18,20),ForeColor=Color.White};
        var options=new CheckBox{Bounds=new Rectangle(24,90,464,34),Text="同时清除当前设备的身份、聊天记录和模型设置"};
        var yes=new Button{Bounds=new Rectangle(368,150,114,40),Text="确认卸载",DialogResult=DialogResult.Yes};
        var no=new Button{Bounds=new Rectangle(244,150,110,40),Text="取消",DialogResult=DialogResult.Cancel};
        Style(yes);Style(no,true);prompt.CancelButton=no;prompt.AcceptButton=no;
        prompt.Controls.AddRange(new Control[]{new Label{Bounds=new Rectangle(24,23,462,60),Text="卸载程序并移除快捷方式。默认保留个人数据。工作区中的文件始终保留。"},options,yes,no});
        if(prompt.ShowDialog()!=DialogResult.Yes)return false;
        if(options.Checked && MessageBox.Show("清除以下位置的设备身份、聊天和个人设置？此操作无法撤销。\n"+profile,"确认清除",MessageBoxButtons.YesNo,MessageBoxIcon.Warning,MessageBoxDefaultButton.Button2)!=DialogResult.Yes)return false;
        CheckClosed();
        if(options.Checked)ClearProfile(profile);
        RemovePackage(root);
        foreach(var menu in Menus())if(!String.IsNullOrEmpty(menu))File.Delete(Path.Combine(menu,"Rhyaxon 潮生.lnk"));
        Registry.CurrentUser.DeleteSubKeyTree(Key,false);
        if(!Same(Environment.ProcessPath,Uninstaller))File.Delete(Uninstaller);
        else try {File.Move(Uninstaller,Path.Combine(Path.GetTempPath(),"Rhyaxon-Removed-"+Guid.NewGuid()+".tmp"));}catch(IOException){}
        return true;
    }
    async Task Install(bool launch=true){
        if(busy)return;
        busy=true;next.Enabled=browse.Enabled=repair.Enabled=remove.Enabled=false;message.Text="正在安装潮生、工程工具与桌面组件…";bar.Style=ProgressBarStyle.Marquee;bar.Visible=true;
        try{
            if(!test)CheckClosed();
            await Task.Run((Action)Extract);
            bar.Value=100;message.Text="正在打开工作台…";
            string exe=Path.Combine(root,"Rhyaxon.exe");
            if(test){
                // Exercise a second install in place, preserving an unrelated file.
                File.WriteAllText(Path.Combine(root,"user-note.txt"),"preserve");
                await Task.Run((Action)Extract);
                await Task.Run(()=>RemovePackage(backup));
                if(!File.Exists(Path.Combine(backup,"user-note.txt")))throw new IOException("Update removed user file");
                File.Delete(Path.Combine(backup,"user-note.txt"));Directory.Delete(backup);
                var p=Process.Start(exe,"--self-check");
                bool done=await Task.Run(()=>p.WaitForExit(75000));
                Environment.ExitCode=done?p.ExitCode:88;
                if(done&&p.ExitCode==0&&Environment.GetEnvironmentVariable("RHYAXON_TEST_KEEP")!="1"){
                    await Task.Run(()=>RemovePackage(root));
                    if(Directory.Exists(root))throw new IOException("Package was not removed");
                }
            }else{
                foreach(var menu in Menus()){
                    // Shell policies may prohibit shortcuts. Keep the installed app usable.
                    try { if(!String.IsNullOrEmpty(menu))Shortcut(menu,exe); }
                    catch(Exception ex) when (ex is UnauthorizedAccessException || ex is IOException ||
                        ex is System.Runtime.InteropServices.COMException || ex is ArgumentException) { }
                }
                string uninstaller=Uninstaller;
                Directory.CreateDirectory(Path.GetDirectoryName(uninstaller));
                File.Copy(exe,uninstaller,true);
                using(var key=Registry.CurrentUser.CreateSubKey(Key)){
                    key.SetValue("DisplayName","Rhyaxon · 潮生");key.SetValue("DisplayVersion",Assembly.GetExecutingAssembly().GetName().Version.ToString(3));
                    key.SetValue("DisplayIcon",exe);key.SetValue("InstallLocation",root);
                    key.SetValue("UninstallString","\""+uninstaller+"\" --uninstall");
                    key.SetValue("NoModify",1);key.SetValue("NoRepair",1);
                }
                await Task.Run(()=>{
                    if(Directory.Exists(backup)){
                        if(Installed(backup))RemovePackage(backup);
                        else if(!Directory.EnumerateFileSystemEntries(backup).Any())Directory.Delete(backup);
                    }
                    if(!Same(root,original)&&Installed(original))RemovePackage(original);
                });
                if(launch)Process.Start(exe);
                else MessageBox.Show(this,"修复完成，设备设置和工作区已保留。","潮生");
            }
            busy=false;Close();
        }catch(Exception ex){
            if(test)File.WriteAllText(Path.Combine(Path.GetTempPath(),"install-failure.log"),ex.ToString());
            busy=false; next.Enabled=browse.Enabled=repair.Enabled=remove.Enabled=true;next.Text="重新尝试";bar.Visible=false;
            message.Text="安装未完成。"+ex.Message;message.AutoEllipsis=true;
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
