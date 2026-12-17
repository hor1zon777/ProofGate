//! Single-threaded Web Worker ABI. The caller writes the challenge nonce
//! and salt, then reads a 32-byte result. Cost profiles are fixed on both ends.
use std::cell::RefCell;

thread_local! {
    static IO: RefCell<[u8; 160]> = const { RefCell::new([0; 160]) };
}

#[unsafe(no_mangle)]
pub extern "C" fn io_ptr() -> *mut u8 {
    IO.with(|io| io.as_ptr().cast::<u8>())
}

#[unsafe(no_mangle)]
pub extern "C" fn derive(method: u32, nonce_len: usize, salt_len: usize, counter: u32) -> i32 {
    if !(8..=60).contains(&nonce_len) || !(8..=64).contains(&salt_len) || counter >= 625 {
        return 0;
    }
    IO.with(|io| {
        let mut data = io.borrow_mut();
        let (password, tail) = data.split_at_mut(64);
        let (salt, output) = tail.split_at_mut(64);
        password[nonce_len..nonce_len + 4].copy_from_slice(&counter.to_be_bytes());
        let pw = &password[..nonce_len + 4];
        let salt = &salt[..salt_len];
        let ok = match method {
            1 | 3 => {
                let rounds = if method == 3 { 2 } else { 1 };
                let Ok(params) = argon2::Params::new(2048, rounds, 1, Some(32)) else {
                    return 0;
                };
                let argon = argon2::Argon2::new(
                    argon2::Algorithm::Argon2id,
                    argon2::Version::V0x13,
                    params,
                );
                argon.hash_password_into(pw, salt, output).is_ok()
            }
            2 | 4 => {
                let log_n = if method == 4 { 11 } else { 10 };
                let Ok(params) = scrypt::Params::new(log_n, 8, 1, 32) else {
                    return 0;
                };
                scrypt::scrypt(pw, salt, &params, output).is_ok()
            }
            _ => false,
        };
        i32::from(ok)
    })
}
