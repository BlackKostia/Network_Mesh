package io.github.blackkostia.networkmesh

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import android.util.Base64
import android.util.Log
import org.json.JSONException
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.IOException
import java.security.KeyStore
import java.security.SecureRandom
import java.security.UnrecoverableKeyException
import javax.crypto.AEADBadTagException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

/**
 * The key of the saved secrets. It lies in a file, encrypted with a key that the Android
 * Keystore never gives out, so a copy of the files opens nothing on another phone.
 */
object Vault {
    /** Without a [key], [id] says why: "locked" when it may work later, "lost" when it will not. */
    class Key(val id: String, val key: ByteArray)

    private class NoKey : Exception("the Keystore has no such key")

    private const val STORE = "AndroidKeyStore"
    private const val CIPHER = "AES/GCM/NoPadding"
    private fun file(dir: File) = File(dir, "vault.key")
    private fun alias(id: String) = "vault-$id"

    /** Takes the key of [dir], or makes one the first time. */
    @Synchronized
    fun open(dir: File): Key = find(dir).also { opened = it.key.isNotEmpty() }

    private var opened = false

    private fun find(dir: File): Key {
        if (!file(dir).exists()) return make(dir)
        var why = "locked"
        for (i in 0..2) { // the Keystore of some phones refuses at times
            if (i > 0) Thread.sleep(150)
            try {
                return read(dir)
            } catch (e: Exception) {
                Log.w("NetworkMesh", "the key of the saved secrets does not open", e)
                why = if (gone(e)) "lost" else "locked"
            }
        }
        return Key(why, ByteArray(0))
    }

    /**
     * Makes another key and hands it to [use], which says whether it took it. The old file
     * stays under another name. While a key is open, nothing happens: a second tap must not
     * put a key on the disk that the Go part does not work with.
     */
    @Synchronized
    fun renew(dir: File, use: (Key) -> Boolean): Boolean {
        if (opened) return true
        val old = file(dir)
        val kept = File(dir, "vault.lost-" + System.currentTimeMillis())
        if (old.exists() && !old.renameTo(kept)) return false
        val key = make(dir)
        opened = key.key.isNotEmpty() && use(key)
        if (!opened && kept.exists()) kept.renameTo(old) // nothing has changed
        return opened
    }

    private fun gone(e: Exception) = e is NoKey || e is AEADBadTagException || e is KeyPermanentlyInvalidatedException ||
        e is UnrecoverableKeyException || e is JSONException || e is IllegalArgumentException

    private fun read(dir: File): Key {
        val o = JSONObject(file(dir).readText())
        val id = o.getString("id")
        val store = KeyStore.getInstance(STORE).apply { load(null) }
        val secret = store.getKey(alias(id), null) as? SecretKey ?: throw NoKey()
        val c = Cipher.getInstance(CIPHER)
        c.init(Cipher.DECRYPT_MODE, secret, GCMParameterSpec(128, Base64.decode(o.getString("iv"), Base64.DEFAULT)))
        c.updateAAD(id.toByteArray())
        return Key(id, c.doFinal(Base64.decode(o.getString("key"), Base64.DEFAULT)))
    }

    private fun make(dir: File): Key = try {
        val random = SecureRandom()
        val key = ByteArray(32).also { random.nextBytes(it) }
        val id = ByteArray(8).also { random.nextBytes(it) }.joinToString("") { "%02x".format(it) }
        val spec = KeyGenParameterSpec.Builder(alias(id), KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setKeySize(256).setBlockModes(KeyProperties.BLOCK_MODE_GCM).setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build()
        val secret = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, STORE).apply { init(spec) }.generateKey()
        val c = Cipher.getInstance(CIPHER)
        c.init(Cipher.ENCRYPT_MODE, secret)
        c.updateAAD(id.toByteArray())
        val sealed = c.doFinal(key)
        val text = JSONObject().put("id", id).put("iv", Base64.encodeToString(c.iv, Base64.NO_WRAP)).put("key", Base64.encodeToString(sealed, Base64.NO_WRAP))
        val tmp = File(dir, "vault.key.tmp")
        FileOutputStream(tmp).use {
            it.write(text.toString().toByteArray())
            it.fd.sync()
        }
        if (!tmp.renameTo(file(dir))) throw IOException("the key could not be saved")
        read(dir).also { check(it.key.contentEquals(key)) } // only a key that comes back counts
    } catch (e: Exception) {
        Log.w("NetworkMesh", "no key for the saved secrets", e)
        file(dir).delete()
        Key("locked", ByteArray(0))
    }
}
