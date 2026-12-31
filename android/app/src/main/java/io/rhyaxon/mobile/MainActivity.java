package io.rhyaxon.mobile;

import android.app.Activity;
import android.graphics.Color;
import android.net.Uri;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.View;
import android.webkit.*;

import java.io.*;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import org.json.JSONObject;

// The APK owns the entire page and its dependencies. Only a single origin-
// addressed message port can ask the local subnet node for a phone action.
public final class MainActivity extends Activity {
    private static final String HOME="https://appassets.androidplatform.net/";
    private final ExecutorService io=Executors.newSingleThreadExecutor();
    private final Handler ui=new Handler(Looper.getMainLooper());
    private WebView web;
    private WebMessagePort channel;
    private boolean foreground;
    private JSONObject picking;
    private WebMessagePort pickerPort;

    private void replyPick(WebMessagePort port,JSONObject request,android.content.Intent result){
        io.execute(()->{
            JSONObject reply=new JSONObject();
            try{
                reply.put("id",request.getInt("id"));
                if(("saveContactFile".equals(request.optString("action"))||"savePlanFile".equals(request.optString("action"))||"saveCoopFile".equals(request.optString("action")))){
                    if(result==null)reply.put("value",false);
                    else saveContactFile(request,result.getData(),reply);
                }else reply.put("value",AttachmentPicker.collect(getApplicationContext(),request,result));
            }catch(Exception | OutOfMemoryError e){
                try{
                    reply.put("error",e instanceof AttachmentPicker.SelectionError ?
                       e.getMessage():"未能读取所选文件，请检查格式或重新选择");
                }catch(Exception ignored){}
            }
            ui.post(()->{if(channel==port)port.postMessage(new WebMessage(reply.toString()));});
        });
    }
    private void saveContactFile(JSONObject request,Uri uri,JSONObject reply)throws Exception{
        if(uri==null||!"content".equals(uri.getScheme()))throw new IOException();
        JSONObject data=request.getJSONObject("data");
        String key=java.util.UUID.randomUUID().toString().replace("-","");
        data.remove("name");
        boolean plan="savePlanFile".equals(request.optString("action"));
        if(!plan)data.put("op","saveCoopFile".equals(request.optString("action"))?"jobFile":"save");
        data.put("key",key);
        File file=new File(getCacheDir(),"received-"+key);
        try{
            JSONObject r=Subnet.call(getApplicationContext(),request.put("action",plan?"output":"people"));
            if(r.has("error")){reply.put("error",r.getString("error"));return;}
            try(InputStream in=new FileInputStream(file);OutputStream out=getContentResolver().openOutputStream(uri,"wt")){
                if(out==null)throw new IOException();
                byte[] buf=new byte[65536];int n;
                while((n=in.read(buf))!=-1)out.write(buf,0,n);
            }
            reply.put("value",true);
        }finally{file.delete();}
    }
    @Override protected void onActivityResult(int code,int resultCode,android.content.Intent result){
        super.onActivityResult(code,resultCode,result);
        if(code!=AttachmentPicker.CODE||picking==null)return;
        replyPick(pickerPort,picking,resultCode==RESULT_OK?result:null);
        picking=null;pickerPort=null;
    }

    @Override public void onCreate(Bundle state){
        super.onCreate(state);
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
        prefs.setDomStorageEnabled(true);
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
                        if(raw==null||raw.length()>1048576)return;
                        try{
                            JSONObject request=new JSONObject(raw);
                            if("openSite".equals(request.optString("action"))){
                                JSONObject reply=new JSONObject().put("id",request.getInt("id"));
                                try {
                                    Uri url=Uri.parse(request.getJSONObject("data").getString("url"));
                                    if(!"http".equals(url.getScheme()) || !"127.0.0.1".equals(url.getHost())
                                            || url.getPort()<1 || url.getPort()>65535 || url.getUserInfo()!=null)throw new IOException();
                                    startActivity(new android.content.Intent(android.content.Intent.ACTION_VIEW,url)
                                        .addCategory(android.content.Intent.CATEGORY_BROWSABLE));
                                    reply.put("result",true);
                                }catch(Exception unavailable){reply.put("error","无法打开本机站点，请检查浏览器和站点状态");}
                                port.postMessage(new WebMessage(reply.toString()));
                                return;
                            }
                            boolean save=("saveContactFile".equals(request.optString("action"))||"savePlanFile".equals(request.optString("action"))||"saveCoopFile".equals(request.optString("action")));
                            if(save||"pick".equals(request.optString("action"))){
                                if(picking!=null){replyPick(port,request,null);return;}
                                JSONObject data=request.getJSONObject("data");
                                picking=request;pickerPort=port;
                                try{
                                    if(save){
                                        android.content.Intent create=new android.content.Intent(android.content.Intent.ACTION_CREATE_DOCUMENT)
                                            .addCategory(android.content.Intent.CATEGORY_OPENABLE).setType("application/octet-stream")
                                            .putExtra(android.content.Intent.EXTRA_TITLE,data.optString("name","附件"));
                                        startActivityForResult(create,AttachmentPicker.CODE);
                                    }else{
                                        String device=data.getString("device");
                                        startActivityForResult(AttachmentPicker.open("photo".equals(data.getString("kind")),
                                            "local".equals(device)||device.startsWith("dm:")),AttachmentPicker.CODE);
                                    }
                                }catch(Exception missing){
                                    picking=null;pickerPort=null;
                                    JSONObject error=new JSONObject().put("id",request.getInt("id")).put("error","未找到系统文件选择器");
                                    port.postMessage(new WebMessage(error.toString()));
                                }
                                return;
                            }
                        }catch(Exception invalid){return;}
                        io.execute(()->handle(port,raw));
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
        int id=0;
        String answer;
        try{
            JSONObject request=new JSONObject(raw);
            id=request.getInt("id");
            answer=Subnet.call(getApplicationContext(),request).toString();
        }catch(Exception error){
            answer="{\"id\":"+id+",\"error\":\"手机网络进程暂不可用，请重试\"}";
        }
        final String reply=answer;
        ui.post(()->{if(channel==origin)origin.postMessage(new WebMessage(reply));});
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
