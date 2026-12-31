package io.rhyaxon.mobile;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;
import org.json.JSONObject;

// The WebView can replace a credential but never receives a stored credential.
final class ModelStore {
    private static final String ALIAS = "io.rhyaxon.mobile.model";
    private final SharedPreferences store;

    ModelStore(Context app) {
        store = app.getSharedPreferences("phone_model", Context.MODE_PRIVATE);
    }
    private static SecretKey key(boolean create) throws Exception {
        KeyStore keys = KeyStore.getInstance("AndroidKeyStore");
        keys.load(null);
        SecretKey saved = (SecretKey) keys.getKey(ALIAS, null);
        if (saved != null) return saved;
        if (!create) throw new IOException();
        KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES,"AndroidKeyStore");
        generator.init(new KeyGenParameterSpec.Builder(ALIAS,
            KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build());
        return generator.generateKey();
    }
    JSONObject read() throws Exception {
        String data = store.getString("config",null);
        if (data == null) return null;
        byte[] iv = Base64.decode(store.getString("iv",""),Base64.NO_WRAP);
        Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
        c.init(Cipher.DECRYPT_MODE,key(false),new GCMParameterSpec(128,iv));
        return new JSONObject(new String(c.doFinal(Base64.decode(data,Base64.NO_WRAP)),StandardCharsets.UTF_8));
    }
    void save(JSONObject config) throws Exception {
        SharedPreferences.Editor edit = store.edit().clear();
        if (config != null) {
            Cipher c = Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.ENCRYPT_MODE,key(true));
            byte[] sealed = c.doFinal(config.toString().getBytes(StandardCharsets.UTF_8));
            edit.putString("config",Base64.encodeToString(sealed,Base64.NO_WRAP));
            edit.putString("iv",Base64.encodeToString(c.getIV(),Base64.NO_WRAP));
        }
        if (!edit.commit()) throw new IOException();
    }
}
