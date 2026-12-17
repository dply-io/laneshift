//! Laravel `Encrypter` (AES-128/256-CBC with HMAC, AES-128/256-GCM; the key length picks 128 or 256) and `EncryptCookies` value prefixes.
use crate::{php, Error, Result};
use aes::{Aes128, Aes256};
use aes_gcm::{aead::Aead, aes::cipher::consts::U12, AesGcm, KeyInit, Nonce};
use base64::{engine::general_purpose::STANDARD as B64, Engine};
use cbc::cipher::{block_padding::Pkcs7, BlockDecryptMut, BlockEncryptMut, KeyIvInit};
use hmac::{Hmac, Mac};
use rand::RngCore;
use subtle::ConstantTimeEq;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Cipher {
    Cbc,
    Gcm,
}

#[derive(Clone)]
pub struct Encrypter {
    /// Current key first, then `APP_PREVIOUS_KEYS`.
    keys: Vec<Vec<u8>>,
    cipher: Cipher,
}

fn parse_key(k: &str) -> Result<Vec<u8>> {
    let k = k.trim();
    let raw = match k.strip_prefix("base64:") {
        Some(b) => B64.decode(b).map_err(|e| Error::Config(format!("APP_KEY base64: {e}")))?,
        None => k.as_bytes().to_vec(),
    };
    match raw.len() {
        16 | 32 => Ok(raw),
        n => Err(Error::Config(format!("APP_KEY must be 16 or 32 bytes, got {n}"))),
    }
}

fn cbc_encrypt(key: &[u8], iv: &[u8; 16], plain: &[u8]) -> Vec<u8> {
    match key.len() {
        16 => cbc::Encryptor::<Aes128>::new(key.into(), iv.into()).encrypt_padded_vec_mut::<Pkcs7>(plain),
        _ => cbc::Encryptor::<Aes256>::new(key.into(), iv.into()).encrypt_padded_vec_mut::<Pkcs7>(plain),
    }
}

fn cbc_decrypt(key: &[u8], iv: &[u8], ct: &[u8]) -> Option<Vec<u8>> {
    match key.len() {
        16 => cbc::Decryptor::<Aes128>::new(key.into(), iv.into()).decrypt_padded_vec_mut::<Pkcs7>(ct).ok(),
        _ => cbc::Decryptor::<Aes256>::new(key.into(), iv.into()).decrypt_padded_vec_mut::<Pkcs7>(ct).ok(),
    }
}

/// GCM with a 12-byte nonce; `data` is ciphertext || tag when decrypting.
fn gcm(key: &[u8], iv: &[u8], data: &[u8], enc: bool) -> Option<Vec<u8>> {
    let n = Nonce::from_slice(iv);
    match (key.len(), enc) {
        (16, true) => AesGcm::<Aes128, U12>::new(key.into()).encrypt(n, data).ok(),
        (16, false) => AesGcm::<Aes128, U12>::new(key.into()).decrypt(n, data).ok(),
        (_, true) => AesGcm::<Aes256, U12>::new(key.into()).encrypt(n, data).ok(),
        (_, false) => AesGcm::<Aes256, U12>::new(key.into()).decrypt(n, data).ok(),
    }
}

impl Encrypter {
    pub fn new(app_key: &str, previous: &[String], cipher: Cipher) -> Result<Self> {
        let keys = std::iter::once(app_key).chain(previous.iter().map(String::as_str)).map(parse_key).collect::<Result<_>>()?;
        Ok(Self { keys, cipher })
    }

    pub fn encrypt(&self, plain: &[u8]) -> Result<String> {
        let key = &self.keys[0];
        let mut j = serde_json::Map::new();
        let mut iv = [0u8; 16];
        rand::thread_rng().fill_bytes(&mut iv);
        match self.cipher {
            Cipher::Cbc => {
                let ct = cbc_encrypt(key, &iv, plain);
                let (iv, value) = (B64.encode(iv), B64.encode(ct));
                j.insert("mac".into(), mac(key, &iv, &value).into());
                j.insert("iv".into(), iv.into());
                j.insert("value".into(), value.into());
                j.insert("tag".into(), "".into());
            }
            Cipher::Gcm => {
                let iv = &iv[..12];
                let mut ct = gcm(key, iv, plain, true).ok_or_else(|| Error::Crypt("gcm encrypt failed".into()))?;
                let tag = ct.split_off(ct.len() - 16);
                j.insert("iv".into(), B64.encode(iv).into());
                j.insert("value".into(), B64.encode(ct).into());
                j.insert("mac".into(), "".into());
                j.insert("tag".into(), B64.encode(tag).into());
            }
        }
        Ok(B64.encode(serde_json::to_vec(&j)?))
    }

    /// Decrypt a Laravel payload, trying every configured key.
    pub fn decrypt(&self, payload: &str) -> Result<Vec<u8>> {
        let bad = |m: &str| Error::Crypt(m.into());
        // validated and base64-decoded as `Encrypter::getJsonPayload` / `decrypt` do
        let j: serde_json::Value = serde_json::from_slice(&php::base64(payload))?;
        let f = |n: &str| j.get(n).and_then(|v| v.as_str()).ok_or_else(|| bad("payload missing field"));
        let (iv_s, val_s, mac_s) = (f("iv")?, f("value")?, f("mac")?);
        let tag = match j.get("tag") {
            None | Some(serde_json::Value::Null) => None,
            // PHP's empty(): "" and "0" mean no tag
            Some(serde_json::Value::String(t)) => (!t.is_empty() && t != "0").then(|| php::base64(t)),
            Some(_) => return Err(bad("tag")),
        };
        if tag.as_ref().is_some_and(|t| t.len() != 16) {
            return Err(bad("tag"));
        }
        let iv = php::base64_strict(iv_s).filter(|iv| iv.len() == if tag.is_some() { 12 } else { 16 }).ok_or_else(|| bad("iv"))?;
        let ct = php::base64(val_s);
        for key in &self.keys {
            if let Some(tag) = &tag {
                if let Some(p) = gcm(key, &iv, &[ct.as_slice(), tag].concat(), false) {
                    return Ok(p);
                }
            } else if bool::from(mac(key, iv_s, val_s).as_bytes().ct_eq(mac_s.as_bytes())) {
                if let Some(p) = cbc_decrypt(key, &iv, &ct) {
                    return Ok(p);
                }
            }
        }
        Err(bad("could not decrypt payload (bad key, MAC or tag)"))
    }

    /// Encrypt a cookie value the way `EncryptCookies` does (HMAC prefix, not serialized).
    pub fn encrypt_cookie(&self, name: &str, value: &str) -> Result<String> {
        let key = &self.keys[0];
        self.encrypt(format!("{}|{}", cookie_prefix(name, key), value).as_bytes())
    }

    /// Decrypt and validate a cookie / `X-XSRF-TOKEN` value (percent-decoded first). `None` if invalid.
    pub fn decrypt_cookie(&self, name: &str, raw: &str) -> Option<String> {
        let v = percent_encoding::percent_decode_str(raw).decode_utf8().ok()?;
        let mut plain = self.decrypt(&v).ok()?;
        // Cookies encrypted with `serialize=true` carry a PHP serialized string.
        if plain.starts_with(b"s:") {
            if let Ok(php::Value::Str(s)) = php::unserialize(&plain) {
                plain = s;
            }
        }
        let plain = String::from_utf8(plain).ok()?;
        let (prefix, value) = plain.split_once('|')?;
        self.keys
            .iter()
            .any(|k| bool::from(cookie_prefix(name, k).as_bytes().ct_eq(prefix.as_bytes())))
            .then(|| value.to_string())
    }
}

fn mac(key: &[u8], iv: &str, value: &str) -> String {
    let mut m = <Hmac<sha2::Sha256> as Mac>::new_from_slice(key).unwrap();
    m.update(iv.as_bytes());
    m.update(value.as_bytes());
    hex::encode(m.finalize().into_bytes())
}

/// `CookieValuePrefix::create` without the trailing `|`.
fn cookie_prefix(name: &str, key: &[u8]) -> String {
    let mut m = <Hmac<sha1::Sha1> as Mac>::new_from_slice(key).unwrap();
    m.update(format!("{name}v2").as_bytes());
    hex::encode(m.finalize().into_bytes())
}

/// Laravel's `Crypt` facade: `encrypt`/`decrypt` PHP-serialize the value (so PHP's `Crypt::decrypt` returns the
/// same string/array/int back); `encrypt_string`/`decrypt_string` carry the raw text (`serialize: false`).
#[derive(Clone)]
pub struct Crypt(pub Encrypter);

impl Crypt {
    pub fn new(app_key: &str, previous: &[String], cipher: Cipher) -> Result<Self> {
        Ok(Self(Encrypter::new(app_key, previous, cipher)?))
    }
    pub fn encrypt(&self, value: &php::Value) -> Result<String> {
        self.0.encrypt(&php::serialize(value))
    }
    /// Fails if the payload was produced with `serialize: false` and is not valid PHP serialization.
    pub fn decrypt(&self, payload: &str) -> Result<php::Value> {
        php::unserialize(&self.0.decrypt(payload)?)
    }
    pub fn encrypt_string(&self, value: &str) -> Result<String> {
        self.0.encrypt(value.as_bytes())
    }
    /// Fails when the text is not UTF-8, which PHP allows: read such a payload with
    /// [`decrypt_string_bytes`](Self::decrypt_string_bytes).
    pub fn decrypt_string(&self, payload: &str) -> Result<String> {
        String::from_utf8(self.decrypt_string_bytes(payload)?).map_err(|_| Error::Crypt("payload is not UTF-8: use decrypt_string_bytes".into()))
    }
    /// PHP's `Crypt::decryptString`, whose strings are bytes.
    pub fn decrypt_string_bytes(&self, payload: &str) -> Result<Vec<u8>> {
        self.0.decrypt(payload)
    }
}
