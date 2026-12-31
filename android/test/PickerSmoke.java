package io.rhyaxon.mobile;

import android.content.Intent;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Color;
import android.graphics.pdf.PdfDocument;
import org.json.JSONObject;
import java.io.File;
import java.io.FileOutputStream;
import java.util.ArrayList;

// Run via app_process from a disposable USB test directory. Nothing is installed.
public class PickerSmoke {
    public static void main(String[] args)throws Exception {
        Intent photos=AttachmentPicker.open(true,true);
        Intent files=AttachmentPicker.open(false,false);
        if(!photos.getAction().equals(Intent.ACTION_OPEN_DOCUMENT)||!photos.getType().equals("image/*")
            ||!photos.getBooleanExtra(Intent.EXTRA_ALLOW_MULTIPLE,false)||files.getBooleanExtra(Intent.EXTRA_ALLOW_MULTIPLE,true)
            ||!files.getType().equals("*/*"))throw new AssertionError("document intents");
        File source=new File("sample");
        Bitmap b=Bitmap.createBitmap(3100,720,Bitmap.Config.ARGB_8888);
        b.eraseColor(Color.BLUE);
        try(FileOutputStream out=new FileOutputStream(source)){b.compress(Bitmap.CompressFormat.PNG,100,out);}
        b.recycle();
        JSONObject photo=new JSONObject().put("name","示例.png");
        AttachmentPicker.image(source,photo,true);
        if(!photo.getBoolean("image")||!photo.getString("thumb").startsWith("data:image/jpeg;base64,")
             ||BitmapFactory.decodeFile(source.getAbsolutePath()).getWidth()!=2560)throw new AssertionError("photo");
        File doc=new File("example.pdf");
        PdfDocument pdf=new PdfDocument();
        try(FileOutputStream out=new FileOutputStream(doc)){
            for(int i=0;i<2;i++){
                PdfDocument.Page page=pdf.startPage(new PdfDocument.PageInfo.Builder(500,700,i).create());
                page.getCanvas().drawColor(i==0?Color.BLUE:Color.RED);
                pdf.finishPage(page);
            }
            pdf.writeTo(out);
        }finally{pdf.close();}
        JSONObject f=new JSONObject();
        ArrayList<File> pages=new ArrayList<>();
        AttachmentPicker.pdf(doc,f,pages);
        if(f.getInt("pages")!=2||pages.size()!=2)throw new AssertionError("page count");
        for(int i=0;i<2;i++){
            int c=BitmapFactory.decodeFile(pages.get(i).getAbsolutePath()).getPixel(100,100);
            if((i==0?Color.blue(c):Color.red(c))<220)throw new AssertionError("page order");
        }
        System.out.println("PASS native document intents, image decode, resize, thumbnail and PDF rendering in page order");
    }
}
