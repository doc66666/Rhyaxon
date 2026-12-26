using System;
using System.Collections.Generic;
using System.Drawing;
using System.Runtime.InteropServices;
using System.Windows.Forms;

// The single-file Framework installer cannot depend on an adjacent .config.
// Keep sizes in 96-dpi units. Docked WebView2 manages its own raster scale.
class ClientForm : Form {
    [DllImport("user32.dll")] static extern uint GetDpiForWindow(IntPtr hwnd);
    [DllImport("dwmapi.dll")] static extern int DwmSetWindowAttribute(IntPtr window,int attribute,ref int value,int bytes);
    protected override void OnHandleCreated(EventArgs e) {
        base.OnHandleCreated(e);
        if(BackColor.GetBrightness()<0.4f){
            int dark=1;
            DwmSetWindowAttribute(Handle,20,ref dark,sizeof(int));
        }
    }
    readonly Dictionary<Control,Rectangle> layout=new Dictionary<Control,Rectangle>();
    Font ui;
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
        var old=ui;
        ui=new Font("Microsoft YaHei UI",Px(15),FontStyle.Regular,GraphicsUnit.Pixel);
        Font=ui;
        if(old!=null)old.Dispose();
    }
    void UpdateDpi(int dpi){
        scale=dpi;
        UseFont();
        MinimumSize=Pixels(minimum);
        foreach(var entry in layout){
            var r=entry.Value;
            entry.Key.Bounds=Rectangle.FromLTRB(Px(r.Left),Px(r.Top),Px(r.Right),Px(r.Bottom));
        }
        Invalidate(true);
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
    }
}
