using System;
using System.Collections.Generic;
using System.Drawing;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Windows.Forms;

// Keep sizes in 96-dpi units. Docked WebView2 manages its own raster scale.
class ClientForm : Form {
    internal static void CheckErrors(){
        Environment.ExitCode=1;
        Application.SetUnhandledExceptionMode(UnhandledExceptionMode.CatchException);
        Application.ThreadException+=(sender,e)=>{
            try { System.IO.File.WriteAllText(System.IO.Path.Combine(System.IO.Path.GetTempPath(),"failure.log"),e.Exception.ToString()); }
            finally { Environment.Exit(2); }
        };
    }
    [DllImport("user32.dll")] static extern uint GetDpiForWindow(IntPtr hwnd);
    [DllImport("dwmapi.dll")] static extern int DwmSetWindowAttribute(IntPtr window,int attribute,ref int value,int bytes);
    protected override void OnHandleCreated(EventArgs e) {
        base.OnHandleCreated(e);
        if(BackColor.GetBrightness()<0.4f){
            int dark=1, none=unchecked((int)0xfffffffe);
            DwmSetWindowAttribute(Handle,20,ref dark,sizeof(int));
            // DWMWA_BORDER_COLOR = DWMWA_COLOR_NONE. Older Windows ignores it.
            DwmSetWindowAttribute(Handle,34,ref none,sizeof(int));
        }
    }
    readonly Dictionary<Control,Rectangle> layout=new Dictionary<Control,Rectangle>();
    Font ui;
    Icon windowIcon;
    int scale;
    Size minimum;
    protected int Px(int value){ return (int)Math.Round(value*scale/96.0); }
    Size Pixels(Size size){return new Size(Px(size.Width),Px(size.Height));}
    public ClientForm(){
        AutoScaleMode=AutoScaleMode.None;
        scale=96;
        UseFont();
    }
    void UseFont() {
        // WinForms can keep the original Font when assigned an equal value.
        // In particular, the first DPI update on a 100% display is a no-op.
        if(ui!=null && ui.Size==Px(15))return;
        var old=ui;
        ui=new Font("Microsoft YaHei UI",Px(15),FontStyle.Regular,GraphicsUnit.Pixel);
        Font=ui;
        if(old!=null)old.Dispose();
    }
    void UpdateDpi(int dpi){
        scale=dpi;
        UseFont();
        var old=windowIcon;
        Icon=windowIcon=BrandIcon(32);
        if(old!=null)old.Dispose();
        MinimumSize=Pixels(minimum);
        foreach(var entry in layout){
            var r=entry.Value;
            entry.Key.Bounds=Rectangle.FromLTRB(Px(r.Left),Px(r.Top),Px(r.Right),Px(r.Bottom));
        }
        Invalidate(true);
    }
    protected Icon BrandIcon(int logicalSize){
        int size=Px(logicalSize);
        using(var stream=Assembly.GetExecutingAssembly().GetManifestResourceStream("brand.ico"))
            return new Icon(stream,size,size);
    }
    protected override void OnLoad(EventArgs e) {
        Size logical=ClientSize;
        minimum=MinimumSize;
        foreach(Control child in Controls)
            if(child.Dock==DockStyle.None)layout[child]=child.Bounds;
        int dpi;
        try{dpi=(int)GetDpiForWindow(Handle);}
        catch(EntryPointNotFoundException){using(var g=CreateGraphics())dpi=(int)g.DpiX;}
        SuspendLayout();
        UpdateDpi(dpi>0?dpi:96);
        var area=Screen.FromHandle(Handle).WorkingArea;
        var size=Pixels(logical);
        ClientSize=new Size(Math.Min(size.Width,area.Width-Px(32)),Math.Min(size.Height,area.Height-Px(68)));
        if(StartPosition==FormStartPosition.CenterParent && Owner!=null) CenterToParent();
        else CenterToScreen();
        ResumeLayout(true);
        base.OnLoad(e);
    }
    protected override void WndProc(ref Message m) {
        const int WM_DPICHANGED=0x02E0;
        if(m.Msg==WM_DPICHANGED && scale!=0 && !IsDisposed){
            int dpi=(int)(m.WParam.ToInt64()&65535);
            if(dpi>0){
                var r=(Rect)Marshal.PtrToStructure(m.LParam,typeof(Rect));
                SuspendLayout();
                UpdateDpi(dpi);
                Bounds=Rectangle.FromLTRB(r.left,r.top,r.right,r.bottom);
                ResumeLayout(true);
                m.Result=IntPtr.Zero;
                return;
            }
        }
        base.WndProc(ref m);
    }
    [StructLayout(LayoutKind.Sequential)]
    struct Rect {public int left,top,right,bottom;}
    protected override void Dispose(bool disposing) {
        base.Dispose(disposing);
        if(disposing&&ui!=null){ui.Dispose();ui=null;}
        if(disposing&&windowIcon!=null){windowIcon.Dispose();windowIcon=null;}
    }
}
