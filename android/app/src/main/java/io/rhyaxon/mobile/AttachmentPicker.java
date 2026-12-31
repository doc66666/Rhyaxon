package io.rhyaxon.mobile;

import android.content.ContentResolver;
import android.content.Context;
import android.content.Intent;
import android.database.Cursor;
import android.graphics.*;
import android.graphics.pdf.PdfRenderer;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.util.Base64;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import org.json.JSONArray;
import org.json.JSONObject;

// Only grants returned by Android's document picker. No path, URI or file
// contents cross the WebView bridge when selecting files.
final class AttachmentPicker {
    static final class SelectionError extends IOException {
        SelectionError(String message){super(message);}
    }
    static final int CODE=501;
    private static final int MAX=12<<20;
    static Intent open(boolean photo,boolean local) {
        Intent i=new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE);
        i.setType(photo?"image/*":"*/*");
        i.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,local);
        return i;
    }
    private static String name(ContentResolver r,Uri uri) {
        try(Cursor c=r.query(uri,new String[]{OpenableColumns.DISPLAY_NAME},null,null,null)){
            if(c!=null&&c.moveToFirst()&&!c.isNull(0))
                return c.getString(0).replaceAll("[\\\\/:\\p{Cc}\\p{Cf}]","_");
        }catch(Exception ignored){}
        return "附件";
    }
    private static void jpeg(Bitmap b,File file,int quality)throws IOException{
        try(OutputStream out=new BufferedOutputStream(new FileOutputStream(file))){
            if(!b.compress(Bitmap.CompressFormat.JPEG,quality,out))throw new IOException();
        }
    }
    private static String thumb(Bitmap b){
        double scale=Math.min(1,120.0/Math.max(b.getWidth(),b.getHeight()));
        Bitmap t=Bitmap.createScaledBitmap(b,Math.max(1,(int)(scale*b.getWidth())),Math.max(1,(int)(scale*b.getHeight())),true);
        try(ByteArrayOutputStream buf=new ByteArrayOutputStream()){
            t.compress(Bitmap.CompressFormat.JPEG,75,buf);
            return "data:image/jpeg;base64,"+Base64.encodeToString(buf.toByteArray(),Base64.NO_WRAP);
        }catch(IOException ignored){return "";}
        finally{if(t!=b)t.recycle();}
    }
    static void image(File file,JSONObject f,boolean local)throws Exception{
        Bitmap b=ImageDecoder.decodeBitmap(ImageDecoder.createSource(file),(decoder,info,src)->{
            decoder.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
            int w=info.getSize().getWidth(),h=info.getSize().getHeight();
            double k=Math.min(1,(local?2560.0:1600.0)/Math.max(w,h));
            decoder.setTargetSize(Math.max(1,(int)(w*k)),Math.max(1,(int)(h*k)));
        });
        try{
            f.put("thumb",thumb(b));
            String n=f.getString("name");
            String suffix=n.toLowerCase(Locale.ROOT);
            // Preserve originals in desktop conversations when they fit.
            if(local||file.length()>(512<<10)){
                if(local&&suffix.endsWith(".png")&&file.length()<=(2<<20)){
                    try(FileOutputStream out=new FileOutputStream(file)){if(!b.compress(Bitmap.CompressFormat.PNG,100,out))throw new IOException();}
                }else{
                    Bitmap rgb=Bitmap.createBitmap(b.getWidth(),b.getHeight(),Bitmap.Config.ARGB_8888);
                    try{
                        Canvas c=new Canvas(rgb);c.drawColor(Color.WHITE);c.drawBitmap(b,0,0,null);
                        for(int quality:new int[]{90,78,62}){
                            jpeg(rgb,file,quality);
                            if(file.length()<=(local?(3<<20):(512<<10)))break;
                        }
                    }finally{rgb.recycle();}
                    f.put("name",(n.lastIndexOf('.')>0?n.substring(0,n.lastIndexOf('.')):n)+".jpg");
                }
            }
            f.put("image",true);
        }finally{b.recycle();}
    }
    static void pdf(File input,JSONObject f,List<File> created)throws Exception{
        try(ParcelFileDescriptor fd=ParcelFileDescriptor.open(input,ParcelFileDescriptor.MODE_READ_ONLY);
            PdfRenderer pdf=new PdfRenderer(fd)){
            int pages=pdf.getPageCount();
            if(pages<1)throw new IOException();
            long total=0;
            for(int i=0;i<pages;i++){
                try(PdfRenderer.Page p=pdf.openPage(i)){
                    double k=1600.0/Math.max(p.getWidth(),p.getHeight());
                    Bitmap b=Bitmap.createBitmap(Math.max(1,(int)(k*p.getWidth())),Math.max(1,(int)(k*p.getHeight())),Bitmap.Config.ARGB_8888);
                    try{
                        b.eraseColor(Color.WHITE);
                        p.render(b,null,null,PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY);
                        File page=new File(input+"."+i);
                        created.add(page);jpeg(b,page,82);
                        total+=page.length();
                        if(total>(8<<20))throw new SelectionError("PDF 转为图片后超过 8 MiB，请选择较小的文档");
                    }finally{b.recycle();}
                }
            }
            f.put("pages",pages);
        }
    }
    static JSONArray collect(Context ctx,JSONObject req,Intent result)throws Exception{
        JSONArray files=new JSONArray();
        if(result==null)return files;
        JSONObject data=req.getJSONObject("data");
        String device=data.getString("device");
        boolean local="local".equals(device);
        boolean peer=device.startsWith("dm:");
        long limit=peer?64L<<20:MAX;
        ContentResolver resolver=ctx.getContentResolver();
        Set<Uri> uris=new LinkedHashSet<>();
        if(result.getClipData()!=null){
            for(int i=0;i<result.getClipData().getItemCount();i++)uris.add(result.getClipData().getItemAt(i).getUri());
        }else uris.add(result.getData());
        if(!local&&!peer&&uris.size()>1)throw new SelectionError("电脑会话每次支持一个附件");
        List<File> created=new ArrayList<>();
        boolean ok=false;
        try{
            long bytes=0;
            for(Uri uri:uris){
                if(uri==null||!"content".equals(uri.getScheme()))throw new IOException();
                String token=UUID.randomUUID().toString().replace("-","");
                File file=new File(ctx.getCacheDir(),"pick-"+token);
                created.add(file);
                String label=name(resolver,uri);
                JSONObject f=new JSONObject().put("id",token).put("name",label).put("device",device);
                try(InputStream in=resolver.openInputStream(uri);FileOutputStream out=new FileOutputStream(file)){
                    if(in==null)throw new IOException();
                    byte[] buf=new byte[65536];int n;long count=0;
                    while((n=in.read(buf))!=-1){
                        if((count+=n)>(peer?limit-bytes:limit))throw new SelectionError(peer?"私聊附件合计超过 64 MiB":"附件合计超过 12 MiB");
                        out.write(buf,0,n);
                    }
                }
                if(file.length()==0)throw new SelectionError("不能发送空文件");
                String mime=resolver.getType(uri);
                String ext=label.toLowerCase(Locale.ROOT);
                if("qr".equals(device)){
                    Bitmap bitmap=ImageDecoder.decodeBitmap(ImageDecoder.createSource(file),(d,info,source)->{
                        int w=info.getSize().getWidth(),h=info.getSize().getHeight();
                        double scale=Math.min(1,1800.0/Math.max(w,h));
                        d.setTargetSize(Math.max(1,(int)(scale*w)),Math.max(1,(int)(scale*h)));
                        d.setAllocator(ImageDecoder.ALLOCATOR_SOFTWARE);
                    });
                    try(ByteArrayOutputStream buf=new ByteArrayOutputStream()){
                        if(!bitmap.compress(Bitmap.CompressFormat.JPEG,95,buf))throw new IOException();
                        return files.put("data:image/jpeg;base64,"+Base64.encodeToString(buf.toByteArray(),Base64.NO_WRAP));
                    }finally{bitmap.recycle();}
                }
                if(peer){
                    // Private messages transfer the selected bytes unchanged.
                    f.put("image",mime!=null&&mime.startsWith("image/"));
                }else if((mime!=null&&mime.startsWith("image/")&&!"image/svg+xml".equals(mime))||
                   ext.matches(".*\\.(png|jpe?g|heic|heif|webp|bmp|gif)$"))image(file,f,local);
                else if(local&&("application/pdf".equals(mime)||ext.endsWith(".pdf")))pdf(file,f,created);
                if(!local&&!peer&&file.length()>(512<<10))throw new SelectionError("电脑会话附件上限为 512 KiB，请选择较小的文件");
                bytes+=file.length();
                if(bytes>limit)throw new SelectionError("附件超过大小限制");
                f.put("bytes",file.length());
                File manifest=new File(file+".json");created.add(manifest);
                try(FileOutputStream out=new FileOutputStream(manifest)){out.write(f.toString().getBytes(StandardCharsets.UTF_8));}
                files.put(f);
            }
            ok=true;return files;
        }finally{if(!ok)for(File file:created)file.delete();}
    }
}
