package io.rhyaxon.mobile;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.webkit.*;
import android.util.Base64;
import android.widget.TextView;
import android.widget.Toast;
import java.io.*;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

// The APK owns the entire page and its dependencies. Only a single origin-
// addressed message port can ask the pinned native client for a phone action.
public final class MainActivity extends Activity {
    private static final String HOME="https://appassets.androidplatform.net/";
    private static final int SAVE=900;
    private final ExecutorService io=Executors.newSingleThreadExecutor();
    private final Handler ui=new Handler(Looper.getMainLooper());
    private WebView web;
    private Gateway gateway;
    private Session session;
    private WebMessagePort channel;
    private byte[] pendingFile;
    private int pickId;
    private String token="";
    private boolean foreground;

    @Override public void onCreate(Bundle state){
        super.onCreate(state);
        try{
            gateway=new Gateway(this);
            session=new Session(this,gateway);
        }catch(Exception invalid){
            TextView error=new TextView(this);
            error.setText("无法读取接入站证书，请核对安装包");
            setContentView(error);return;
        }
        web=new WebView(this);
        web.setBackgroundColor(Color.rgb(12,13,14));
        web.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        android.widget.FrameLayout root=new android.widget.FrameLayout(this);
        root.addView(web,new android.widget.FrameLayout.LayoutParams(-1,-1));
        root.setOnApplyWindowInsetsListener((view,insets)->{
            view.setPadding(insets.getSystemWindowInsetLeft(),insets.getSystemWindowInsetTop(),
                insets.getSystemWindowInsetRight(),insets.getSystemWindowInsetBottom());
            return insets.consumeSystemWindowInsets();
        });
        WebSettings prefs=web.getSettings();
        prefs.setAllowFileAccess(false);
        prefs.setAllowContentAccess(false);
        prefs.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        prefs.setJavaScriptEnabled(true);
        prefs.setCacheMode(WebSettings.LOAD_NO_CACHE);
        prefs.setBlockNetworkLoads(true);
        web.setWebViewClient(new WebViewClient(){
            @Override public boolean shouldOverrideUrlLoading(WebView v, WebResourceRequest r){return true;}
            @Override public WebResourceResponse shouldInterceptRequest(WebView v,WebResourceRequest r){
                String url=r.getUrl().toString();
                if("GET".equals(r.getMethod())&&url.startsWith(HOME)){
                    String name=url.substring(HOME.length());
                    if(name.isEmpty())name="handset.html";
                    if(name.matches("[a-z0-9-]+\\.(html|css|js|woff2)")){
                        String type=name.endsWith(".css")?"text/css":name.endsWith(".js")?"application/javascript":
                                name.endsWith(".woff2")?"font/woff2":"text/html";
                        try{return new WebResourceResponse(type,name.endsWith(".woff2")?null:"utf-8",
                            getAssets().open("studio/"+name));}catch(IOException missing){}
                    }
                }
                return new WebResourceResponse("text/plain","UTF-8",403,"Blocked",null,new ByteArrayInputStream(new byte[0]));
            }
            @Override public void onPageFinished(WebView v,String url){
                if(!HOME.equals(url)||channel!=null)return;
                WebMessagePort[] pipe=web.createWebMessageChannel();
                channel=pipe[0];
                channel.setWebMessageCallback(new WebMessagePort.WebMessageCallback(){
                    @Override public void onMessage(WebMessagePort port,WebMessage m){
                        String raw=m.getData();
                        if(raw!=null&&raw.length()<1024*1024)io.execute(()->handle(port,raw));
                    }
                });
                web.postWebMessage(new WebMessage("studio",new WebMessagePort[]{pipe[1]}),Uri.parse(HOME));
                visibility();
            }
        });
        setContentView(root);
        if(android.os.Build.VERSION.SDK_INT>=33){
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(
                android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT,this::onBackPressed);
        }
        web.loadUrl(HOME);
    }
    private void handle(WebMessagePort origin,String raw){
        JSONObject answer=new JSONObject();
        try{
            JSONObject q=new JSONObject(raw);
            answer.put("id",q.getInt("id"));
            String action=q.getString("action");
            JSONObject data=q.getJSONObject("data");
            JSONObject result;
            if(action.equals("init")){
                token=session.restore();
                result=new JSONObject().put("paired",!token.isEmpty()).put("origin",gateway.origin).put("fingerprint",gateway.fingerprint);
            }else if(action.equals("pick")){
                ui.post(()->pick(answer.optInt("id")));
                return;
            }else if(action.equals("save")){
                byte[] bytes=Base64.decode(data.getString("file"),Base64.DEFAULT);
                String name=data.getString("name").replaceAll("[^\\p{L}\\p{N}._ -]","_");
                ui.post(()->save(name,bytes));
                result=new JSONObject();
            }else if(action.equals("logout")){
                String revoke=token;
                token="";session.clear();
                try{result=gateway.request(action,revoke,data);}
                catch(Exception offline){result=new JSONObject().put("offline",true);}
            }else if(action.equals("pair")){
                if(!token.isEmpty())throw new Gateway.Error(409,"请先断开当前配对");
                token=gateway.request(action,"",data).getString("token");
                result=new JSONObject().put("persistent",session.store(token));
            }else{
                if(token.isEmpty())throw new Gateway.Error(401,"请重新配对");
                result=gateway.request(action,token,data);
                result.remove("token");
            }
            answer.put("value",result);
        }catch(Exception error){
            try{
                int code=error instanceof Gateway.Error?((Gateway.Error)error).code:0;
                if(code==401){token="";session.clear();}
                String reason=error instanceof Gateway.Error?error.getMessage():
                    error instanceof javax.net.ssl.SSLException||error instanceof java.security.cert.CertificateException?
                    "证书验证未通过，请核对接入站":"连接中断，请检查网络后重试";
                answer.put("code",code).put("error",reason);
            }catch(Exception ignored){}
        }
        ui.post(()->{if(channel==origin)origin.postMessage(new WebMessage(answer.toString()));});
    }
    private void save(String name,byte[] bytes){
        if(!foreground||pendingFile!=null)return;
        pendingFile=bytes;
        Intent picker=new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
            .setType("application/octet-stream").putExtra(Intent.EXTRA_TITLE,name);
        try{startActivityForResult(picker,SAVE);}
        catch(Exception e){pendingFile=null;Toast.makeText(this,"无法选择保存位置",Toast.LENGTH_SHORT).show();}
    }
    private void pick(int id){
        if(channel==null||!foreground||pickId!=0){picked(id,null);return;}
        pickId=id;
        Intent picker=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
        try{startActivityForResult(picker,SAVE+1);}
        catch(Exception e){pickId=0;picked(id,null);}
    }
    private void picked(int id,Uri uri){
        io.execute(()->{
            JSONObject answer=new JSONObject();
            try{
                answer.put("id",id);
                JSONObject selected=new JSONObject();
                if(uri!=null&&"content".equals(uri.getScheme())){
                    String name="附件";
                    try(android.database.Cursor c=getContentResolver().query(uri,new String[]{android.provider.OpenableColumns.DISPLAY_NAME},null,null,null)){
                        if(c!=null&&c.moveToFirst()&&!c.isNull(0))name=c.getString(0);
                    }
                    try(InputStream src=getContentResolver().openInputStream(uri);ByteArrayOutputStream buf=new ByteArrayOutputStream()){
                        byte[] part=new byte[8192];int n;
                        while((n=src.read(part))!=-1){
                            if(n+buf.size()>512*1024)throw new IOException();
                            buf.write(part,0,n);
                        }
                        if(buf.size()==0)throw new IOException();
                        selected.put("file",Base64.encodeToString(buf.toByteArray(),Base64.NO_WRAP)).put("name",name);
                    }
                }
                answer.put("value",selected);
            }catch(Exception e){try{answer.put("error","请选择可读取且不超过 512 KB 的非空文件");}catch(Exception ignored){}}
            ui.post(()->{if(channel!=null)channel.postMessage(new WebMessage(answer.toString()));});
        });
    }
    @Override protected void onActivityResult(int id,int status,Intent data){
        super.onActivityResult(id,status,data);
        if(id==SAVE+1){
            int key=pickId;pickId=0;
            if(key!=0)picked(key,status==RESULT_OK&&data!=null?data.getData():null);
            return;
        }
        if(id!=SAVE)return;
        byte[] file=pendingFile;pendingFile=null;
        if(file==null||status!=RESULT_OK||data==null||data.getData()==null)return;
        io.execute(()->{
            try(OutputStream out=getContentResolver().openOutputStream(data.getData())){
                out.write(file);
            }catch(Exception e){ui.post(()->Toast.makeText(this,"未能保存文件",Toast.LENGTH_SHORT).show());}
        });
    }
    private void visibility(){if(channel!=null)channel.postMessage(new WebMessage(foreground?"resume":"pause"));}
    @Override protected void onResume(){super.onResume();foreground=true;if(web!=null)web.onResume();visibility();}
    @Override protected void onPause(){foreground=false;visibility();if(web!=null)web.onPause();super.onPause();}
    @Override public void onBackPressed(){
        if(web==null){super.onBackPressed();return;}
        web.evaluateJavascript("window.studioBack && window.studioBack()",value->{if(!"true".equals(value))moveTaskToBack(true);});
    }
    @Override protected void onDestroy(){
        if(channel!=null){channel.close();channel=null;}
        io.shutdownNow();
        if(web!=null)web.destroy();
        super.onDestroy();
    }
}
