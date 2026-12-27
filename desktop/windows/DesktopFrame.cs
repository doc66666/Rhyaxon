using System;
using System.Drawing;
using System.IO;
using System.Reflection;
using System.Runtime.InteropServices;
using System.Text.Json;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;

// Keep the native sizable frame, system menu and window styles. Replace only the
// caption, so Windows still handles snapping, taskbar actions and monitor bounds.
class DesktopFrame : ClientForm {
    const int WM_NCCALCSIZE=0x83, WM_NCHITTEST=0x84, WM_SYSCOMMAND=0x112, WM_WINDOWPOSCHANGED=0x47;
    const int SC_MINIMIZE=0xf020, SC_MAXIMIZE=0xf030, SC_RESTORE=0xf120, SC_CLOSE=0xf060;
    [DllImport("user32.dll")] static extern bool IsZoomed(IntPtr hwnd);
    [DllImport("user32.dll")] static extern bool PostMessage(IntPtr hwnd,int msg,IntPtr wp,IntPtr lp);
    [DllImport("user32.dll")] static extern bool SetWindowPos(IntPtr hwnd,IntPtr after,int x,int y,int w,int h,int flags);
    readonly Button[] caption=new Button[3];
    bool integrated, restoring;

    protected async System.Threading.Tasks.Task UseHeader(CoreWebView2 core, Uri site) {
        // Leave the native title bar in place on older runtimes and on startup failure.
        try { core.Settings.IsNonClientRegionSupportEnabled=true; }
        catch(NotImplementedException) { return; }
        using(var reader=new StreamReader(Assembly.GetExecutingAssembly().GetManifestResourceStream("frame.css"))){
            string origin=JsonSerializer.Serialize(site.GetLeftPart(UriPartial.Authority));
            string css=JsonSerializer.Serialize(reader.ReadToEnd());
            await core.AddScriptToExecuteOnDocumentCreatedAsync(
                "if(window===top && location.origin==="+origin+"){"+
                "const sheet=new CSSStyleSheet();sheet.replaceSync("+css+");"+
                "document.adoptedStyleSheets=[...document.adoptedStyleSheets,sheet];}");
        }
        caption[0]=CaptionButton("最小化","\ue921",SC_MINIMIZE);
        caption[1]=CaptionButton("最大化","\ue922",SC_MAXIMIZE);
        caption[2]=CaptionButton("关闭","\ue8bb",SC_CLOSE);
        integrated=true;
        // SWP_FRAMECHANGED without moving or activating the window.
        SetWindowPos(Handle,IntPtr.Zero,0,0,0,0,0x37);
        ArrangeCaption();
    }
    Button CaptionButton(string name,string glyph,int command) {
        var button=new Button{
            AccessibleName=name,Text=glyph,TabStop=false,FlatStyle=FlatStyle.Flat,
            ForeColor=Color.FromArgb(218,220,222),BackColor=BackColor,UseVisualStyleBackColor=false,
            Font=new Font("Segoe MDL2 Assets",10,GraphicsUnit.Pixel)
        };
        button.FlatAppearance.BorderSize=0;
        button.FlatAppearance.MouseOverBackColor=command==SC_CLOSE?Color.FromArgb(196,43,28):Color.FromArgb(43,44,46);
        button.Click+=delegate{
            int action=command==SC_MAXIMIZE && IsZoomed(Handle)?SC_RESTORE:command;
            PostMessage(Handle,WM_SYSCOMMAND,new IntPtr(action),IntPtr.Zero);
        };
        Controls.Add(button);
        button.BringToFront();
        return button;
    }
    protected override void OnResize(EventArgs e) {
        base.OnResize(e);
        ArrangeCaption();
    }
    void ArrangeCaption() {
        if(!integrated || WindowState==FormWindowState.Minimized)return;
        bool maximized=IsZoomed(Handle);
        caption[1].Text=maximized?"\ue923":"\ue922";
        caption[1].AccessibleName=maximized?"还原":"最大化";
        int top=maximized?0:Px(4);
        if(Padding.Top!=top)Padding=new Padding(0,top,0,0);
        for(int i=0;i<caption.Length;i++){
            var button=caption[i];
            if(button.Font.Size!=Px(10)){
                var old=button.Font;
                button.Font=new Font("Segoe MDL2 Assets",Px(10),GraphicsUnit.Pixel);
                old.Dispose();
            }
            button.Bounds=new Rectangle(ClientSize.Width-Px((3-i)*44),top,Px(44),Px(32)-top);
        }
    }
    protected override void SetBoundsCore(int x,int y,int width,int height,BoundsSpecified specified) {
        // Windows already restored the actual bounds. WinForms would add the
        // removed title and border again on every restore from max/minimized.
        if(restoring && WindowState==FormWindowState.Normal && specified==BoundsSpecified.All)return;
        base.SetBoundsCore(x,y,width,height,specified);
    }
    protected override void WndProc(ref Message m) {
        if(integrated && m.Msg==WM_WINDOWPOSCHANGED){
            restoring=true;
            try {base.WndProc(ref m);}
            finally {restoring=false;}
            return;
        }
        if(integrated && m.Msg==WM_NCCALCSIZE){
            // Let Windows compute the invisible resize margins on all monitors.
            // Only the top edge includes a caption. When maximized the frame
            // extends beyond the work area by the same amount on each edge.
            int left=Marshal.ReadInt32(m.LParam,0), top=Marshal.ReadInt32(m.LParam,4);
            base.WndProc(ref m);
            if(IsZoomed(m.HWnd))top+=Marshal.ReadInt32(m.LParam,0)-left;
            Marshal.WriteInt32(m.LParam,4,top);
            m.Result=IntPtr.Zero;
            return;
        }
        if(integrated && m.Msg==WM_NCHITTEST && !IsZoomed(m.HWnd)){
            var point=PointToClient(new Point(unchecked((int)m.LParam.ToInt64())));
            if(point.Y<Padding.Top){
                int hit=point.X<Px(8)?13:point.X>=ClientSize.Width-Px(8)?14:12; // HTTOPLEFT, HTTOPRIGHT, HTTOP
                m.Result=new IntPtr(hit);
                return;
            }
        }
        base.WndProc(ref m);
    }
}
