//! Laravel's `Hash`: bcrypt (`$2y$`, `$2a$`, `$2b$`) and argon2id (`$argon2id$`), verifiable both ways with PHP's
//! `password_hash` / `password_verify`. `make` is bcrypt with cost `HASH_COST` (default 12) and a `$2y$` prefix.
use crate::{Error, Result};
use argon2::{password_hash::{PasswordHash, PasswordVerifier}, Argon2};

pub struct Hash;

/// Highest bcrypt cost `check` will verify (Go's `Hash.MaxCost` default).
pub const MAX_COST: u32 = 14;

fn cost() -> u32 {
    std::env::var("HASH_COST").ok().and_then(|c| c.parse().ok()).unwrap_or(12)
}

/// Cost of a canonical 60-byte bcrypt hash (`$2y$NN$...`): exactly two ASCII digits, so no parser can read it differently.
fn bcrypt_cost(h: &str) -> Option<u32> {
    let b = h.as_bytes();
    (b.len() == 60 && b[4].is_ascii_digit() && b[5].is_ascii_digit() && b[6] == b'$').then(|| ((b[4] - b'0') * 10 + (b[5] - b'0')) as u32)
}

impl Hash {
    pub fn make(plain: &str) -> Result<String> {
        Self::make_with_cost(plain, cost())
    }

    pub fn make_with_cost(plain: &str, cost: u32) -> Result<String> {
        let h = bcrypt::hash_with_result(plain, cost).map_err(|e| Error::Crypt(e.to_string()))?;
        Ok(h.format_for_version(bcrypt::Version::TwoY))
    }

    /// `password_verify`. Unknown formats (and an empty hash) are simply `false`, and so is a bcrypt hash
    /// above [`MAX_COST`], refused before any rounds run.
    pub fn check(plain: &str, hashed: &str) -> bool {
        Self::check_with_max_cost(plain, hashed, MAX_COST)
    }

    /// `check` with your own ceiling on the bcrypt cost (Go's `Hash.MaxCost`).
    pub fn check_with_max_cost(plain: &str, hashed: &str, max_cost: u32) -> bool {
        if hashed.starts_with("$argon2id$") {
            return PasswordHash::new(hashed).is_ok_and(|p| {
                // Go's ceilings (256 MiB, 10 passes, 16 lanes, 16..=64 byte digest); Laravel's defaults are 64 MiB / 4 / 1
                let within = |name, max| p.params.get_decimal(name).is_some_and(|v| v <= max);
                within("m", 1 << 18) && within("t", 10) && within("p", 16) && p.hash.is_some_and(|h| (16..=64).contains(&h.len()))
                    && Argon2::default().verify_password(plain.as_bytes(), &p).is_ok()
            });
        }
        ["$2y$", "$2a$", "$2b$"].iter().any(|p| hashed.starts_with(p))
            && bcrypt_cost(hashed).is_some_and(|c| c <= max_cost)
            && bcrypt::verify(plain, hashed).unwrap_or(false)
    }

    /// `password_needs_rehash($hashed, PASSWORD_BCRYPT, ['cost' => HASH_COST])`: anything that is not bcrypt at the
    /// configured cost (including argon2id) needs a rehash.
    pub fn needs_rehash(hashed: &str) -> bool {
        Self::needs_rehash_with_cost(hashed, cost())
    }

    pub fn needs_rehash_with_cost(hashed: &str, cost: u32) -> bool {
        let is_bcrypt = hashed.len() == 60 && ["$2y$", "$2a$", "$2b$"].iter().any(|p| hashed.starts_with(p));
        !(is_bcrypt && hashed[4..6].parse::<u32>() == Ok(cost))
    }
}
