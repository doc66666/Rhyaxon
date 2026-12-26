package io.rhyaxon.mobile;

import android.content.Context;
import org.json.JSONObject;
import java.io.*;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.MessageDigest;
import java.security.cert.CertificateFactory;
import java.security.cert.X509Certificate;
import javax.net.ssl.*;

final class Gateway {
    final String origin, fingerprint;
    private final URL api;
    private final X509Certificate certificate;
    private final SSLSocketFactory tls;

    static final class Error extends IOException {
        final int code;
        Error(int code, String message) { super(message); this.code = code; }
    }

    Gateway(Context context) throws Exception {
        try (InputStream in = context.getAssets().open("origin.txt")) {
            origin = read(in, 512);
        }
        api = new URL(origin + "/api/mobile");
        if (!"https".equals(api.getProtocol()) || api.getUserInfo()!=null ||
                !"/api/mobile".equals(api.getFile()) || api.getRef()!=null) throw new IOException();
        try (InputStream in = context.getAssets().open("gateway.der")) {
            certificate = (X509Certificate)CertificateFactory.getInstance("X.509").generateCertificate(in);
        }
        StringBuilder s = new StringBuilder();
        for (byte b : MessageDigest.getInstance("SHA-256").digest(certificate.getEncoded())) {
            if (s.length()>0) s.append(':');
            s.append(String.format("%02X",b & 255));
        }
        fingerprint = s.toString();
        KeyStore trust = KeyStore.getInstance(KeyStore.getDefaultType());
        trust.load(null,null);
        trust.setCertificateEntry("station", certificate);
        TrustManagerFactory tm = TrustManagerFactory.getInstance(TrustManagerFactory.getDefaultAlgorithm());
        tm.init(trust);
        SSLContext ctx = SSLContext.getInstance("TLS");
        ctx.init(null, tm.getTrustManagers(), null);
        tls = ctx.getSocketFactory();
    }

    static String read(InputStream in, int limit) throws IOException {
        if (in==null) return "";
        try (InputStream stream=in; ByteArrayOutputStream out=new ByteArrayOutputStream()){
            byte[] buf = new byte[8192];
            int size;
            while ((size=stream.read(buf))!=-1) {
                if (out.size()+size>limit) throw new IOException();
                out.write(buf,0,size);
            }
            return new String(out.toByteArray(),StandardCharsets.UTF_8);
        }
    }

    JSONObject request(String action, String token, JSONObject data) throws Exception {
        certificate.checkValidity();
        byte[] bytes = data.put("action",action).toString().getBytes(StandardCharsets.UTF_8);
        if (bytes.length>768*1024) throw new Error(400,"消息太长，请分段发送");
        HttpsURLConnection c=(HttpsURLConnection)api.openConnection();
        try {
            // Retain Android hostname verification. No global trust or redirect changes.
            c.setSSLSocketFactory(tls);
            c.setInstanceFollowRedirects(false);
            c.setConnectTimeout(7000);
            c.setReadTimeout(12500);
            c.setUseCaches(false);
            c.setDoOutput(true);
            c.setRequestMethod("POST");
            c.setRequestProperty("Content-Type","application/json");
            c.setRequestProperty("Origin",origin);
            if (!token.isEmpty()) c.setRequestProperty("Authorization","Bearer "+token);
            c.setFixedLengthStreamingMode(bytes.length);
            c.connect();
            if (!certificate.equals(c.getServerCertificates()[0])) throw new SSLPeerUnverifiedException("certificate changed");
            try (OutputStream send=c.getOutputStream()){send.write(bytes);}
            int status=c.getResponseCode();
            if (status!=200) {
                try (InputStream error=c.getErrorStream()) { /* Do not show server details. */ }
                if (status==401) throw new Error(401,action.equals("pair")?"配对码无效或已过期，请重新生成":"授权已结束，请重新配对");
                if (status==403) throw new Error(403,"当前授权不允许此操作");
                if (status==409) throw new Error(409,"设备状态已变化或内容不可用，请刷新后再试");
                if (status==400) throw new Error(400,"请检查输入的内容");
                throw new Error(status,"接入站暂时不可用");
            }
            String result=read(c.getInputStream(),2*1024*1024);
            return "true".equals(result.trim()) ? new JSONObject() : new JSONObject(result);
        } finally {c.disconnect();}
    }
}
