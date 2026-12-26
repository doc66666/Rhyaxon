package io.rhyaxon.mobile;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

// Only the revocable phone session is retained. Never save pairing codes, chats or a model key.
final class Session {
    private static final String ALIAS="rhyaxon.mobile.session.v1";
    private final SharedPreferences prefs;
    private final byte[] endpoint;

    Session(Context context, Gateway gateway) {
        prefs=context.getSharedPreferences("pairing",Context.MODE_PRIVATE);
        endpoint=(gateway.origin+"#"+gateway.fingerprint).getBytes(StandardCharsets.UTF_8);
    }

    private SecretKey key() throws Exception {
        KeyStore ks=KeyStore.getInstance("AndroidKeyStore");
        ks.load(null);
        if(ks.containsAlias(ALIAS))return (SecretKey)ks.getKey(ALIAS,null);
        KeyGenerator gen=KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES,"AndroidKeyStore");
        gen.init(new KeyGenParameterSpec.Builder(ALIAS,KeyProperties.PURPOSE_ENCRYPT|KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build());
        return gen.generateKey();
    }
    void clear(){prefs.edit().clear().apply();}
    String restore(){
        String encrypted=prefs.getString("data","");
        if(encrypted.isEmpty())return "";
        try{
            Cipher c=Cipher.getInstance("AES/GCM/NoPadding");
            byte[] iv=Base64.decode(prefs.getString("iv",""),Base64.NO_WRAP);
            c.init(Cipher.DECRYPT_MODE,key(),new GCMParameterSpec(128,iv));
            c.updateAAD(endpoint);
            return new String(c.doFinal(Base64.decode(encrypted,Base64.NO_WRAP)),StandardCharsets.UTF_8);
        }catch(Exception lost){clear();return "";}
    }
    boolean store(String token){
        try{
            Cipher c=Cipher.getInstance("AES/GCM/NoPadding");
            c.init(Cipher.ENCRYPT_MODE,key());
            c.updateAAD(endpoint);
            String value=Base64.encodeToString(c.doFinal(token.getBytes(StandardCharsets.UTF_8)),Base64.NO_WRAP);
            prefs.edit().putString("iv",Base64.encodeToString(c.getIV(),Base64.NO_WRAP)).putString("data",value).apply();
            return true;
        }catch(Exception lost){clear();return false;}
    }
}
