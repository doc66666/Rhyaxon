package io.rhyaxon.mobile;

import android.content.Context;
import java.io.*;
import java.nio.charset.StandardCharsets;
import org.json.JSONObject;

// A single app-private node survives Activity recreation. The process exits
// on EOF when Android disposes of the app. Nothing listens for local HTTP.
final class Subnet {
    private static Process node;
    private static BufferedReader replies;
    private static BufferedWriter requests;

    private static JSONObject exchange(JSONObject request) throws Exception {
        requests.write(request.toString());
        requests.newLine();
        requests.flush();
        String reply = replies.readLine();
        if (reply == null) throw new EOFException();
        JSONObject value = new JSONObject(reply);
        if (value.getInt("id") != request.getInt("id")) throw new IOException();
        return value;
    }

    private static JSONObject active;
    private static JSONObject configure(JSONObject config) throws Exception {
        JSONObject data = new JSONObject().put("op",config==null?"clear":"apply").put("config",config);
        return exchange(new JSONObject().put("id",0).put("action","model").put("data",data));
    }

    private static JSONObject failed(JSONObject req,String why) throws Exception {
        return new JSONObject().put("id",req.getInt("id")).put("error",why);
    }

    private static boolean resolve(JSONObject request, JSONObject config) {
        try {
            String host = new java.net.URI(config.getString("base")).getHost();
            if (host==null || host.isEmpty()) return false;
            org.json.JSONArray list = new org.json.JSONArray();
            for(java.net.InetAddress addr: java.net.InetAddress.getAllByName(host))
                list.put(addr.getHostAddress());
            request.put("addresses",list);
            return list.length()>0;
        } catch(Exception e) {return false;}
    }

    private static JSONObject handleRequest(Context context,JSONObject request) throws Exception {
        request.remove("addresses");
        String action = request.getString("action");
        JSONObject data = request.optJSONObject("data");
        if ("model".equals(action) && data!=null) {
            String op = data.optString("op");
            JSONObject config = "clear".equals(op)?null:data.getJSONObject("config");
            if (config!=null) {
                if (active!=null && config.optString("key").isEmpty() &&
                    active.getString("base").equals(config.optString("base")))
                    config.put("key",active.optString("key"));
                if ("check".equals(op) && !resolve(request,config))
                    return failed(request,"手机无法解析模型服务地址，请检查网络和地址");
            }
            JSONObject reply = exchange(request);
            if (!reply.has("error") && ("clear".equals(op)||"apply".equals(op))) {
                try {
                    new ModelStore(context).save(config);
                    active=config;
                } catch(Exception e) {
                    configure(active);
                    return failed(request,"手机未能安全保存配置，原设置已保留");
                }
            }
            return reply;
        }
        if ("send".equals(action) && active!=null && data!=null && "local".equals(data.optString("device","local")) &&
            !resolve(request,active))return failed(request,"手机无法连接模型服务，请检查网络和地址");
        return exchange(request);
    }

    static synchronized JSONObject call(Context context, JSONObject request) throws Exception {
        try {
            if (node == null || !node.isAlive()) {
                File home = context.getNoBackupFilesDir();
                File binary = new File(context.getApplicationInfo().nativeLibraryDir, "libhandset.so");
                ProcessBuilder builder = new ProcessBuilder(binary.getAbsolutePath()).directory(home);
                builder.environment().put("HOME", home.getAbsolutePath());
                builder.environment().put("TZ", java.util.TimeZone.getDefault().getID());
                builder.environment().put("TMPDIR", context.getCacheDir().getAbsolutePath());
                builder.redirectError(new File("/dev/null"));
                node = builder.start();
                requests = new BufferedWriter(new OutputStreamWriter(node.getOutputStream(), StandardCharsets.UTF_8));
                replies = new BufferedReader(new InputStreamReader(node.getInputStream(), StandardCharsets.UTF_8));
                active = null;
                JSONObject stored;
                try {stored = new ModelStore(context).read();} catch(Exception unavailable) {stored = null;}
                if (stored!=null && !configure(stored).has("error")) active=stored;
                if (!"init".equals(request.getString("action"))) {
                    JSONObject init = exchange(new JSONObject().put("action","init").put("id",0));
                    if (init.has("error")) return init.put("id", request.getInt("id"));
                }
            }
            return handleRequest(context,request);
        } catch (Exception lost) {
            if (node != null) node.destroy();
            node = null;
            throw lost;
        }
    }
}
