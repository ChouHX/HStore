"use client";

/**
 * 2FA / TOTP 工具的前端实现。
 *
 * 用 Web Crypto 的 HMAC-SHA1 生成标准 TOTP（RFC 6238），
 * 不依赖后端也不依赖第三方库：卡密里的 2FA secret 属于敏感数据，
 * 不应该发到服务器上算。
 */

/** Base32 解码（RFC 4648，忽略空格与连字符，大小写不敏感）。 */
export function base32Decode(input: string): Uint8Array {
  const clean = input.replace(/[\s-]/g, "").toUpperCase().replace(/=+$/, "");
  const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
  let bits = 0;
  let value = 0;
  const out: number[] = [];
  for (const ch of clean) {
    const idx = alphabet.indexOf(ch);
    if (idx < 0) {
      throw new Error(`不是合法的 Base32 字符：${ch}`);
    }
    value = (value << 5) | idx;
    bits += 5;
    if (bits >= 8) {
      out.push((value >>> (bits - 8)) & 0xff);
      bits -= 8;
    }
  }
  return new Uint8Array(out);
}

/** 生成 TOTP 验证码（默认 6 位、30 秒步长、SHA1）。 */
export async function totp(
  secret: string,
  opts: { digits?: number; period?: number; timestamp?: number } = {},
): Promise<string> {
  const digits = opts.digits ?? 6;
  const period = opts.period ?? 30;
  const now = opts.timestamp ?? Date.now();
  const counter = Math.floor(now / 1000 / period);

  const key = base32Decode(secret);
  if (key.length === 0) {
    throw new Error("secret 为空");
  }

  // 8 字节大端计数器
  const buf = new ArrayBuffer(8);
  const view = new DataView(buf);
  view.setUint32(0, Math.floor(counter / 0x100000000));
  view.setUint32(4, counter >>> 0);

  const cryptoKey = await crypto.subtle.importKey(
    "raw",
    key as unknown as BufferSource,
    { name: "HMAC", hash: "SHA-1" },
    false,
    ["sign"],
  );
  const sig = new Uint8Array(await crypto.subtle.sign("HMAC", cryptoKey, buf));

  // 动态截断
  const offset = sig[sig.length - 1] & 0x0f;
  const code =
    (((sig[offset] & 0x7f) << 24) |
      ((sig[offset + 1] & 0xff) << 16) |
      ((sig[offset + 2] & 0xff) << 8) |
      (sig[offset + 3] & 0xff)) %
    10 ** digits;

  return String(code).padStart(digits, "0");
}

/** 当前周期剩余秒数。 */
export function totpRemaining(period = 30): number {
  const now = Math.floor(Date.now() / 1000);
  return period - (now % period);
}

/**
 * 从一段文本里自动挑出可能是 2FA secret 的片段。
 *
 * 卡密常见形态：`邮箱----密码----clientid----refreshtoken`，有些会多带一个
 * 32 位 Base32 的 2FA secret。这里只做保守识别：连续 16~64 位 Base32 字符，
 * 且排除纯小写英文（更像密码）。
 */
export function guessSecrets(text: string): string[] {
  const found = new Set<string>();
  const re = /[A-Z2-7]{16,64}/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text)) !== null) {
    found.add(m[0]);
  }
  return [...found];
}
