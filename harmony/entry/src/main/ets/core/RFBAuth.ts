import { cryptoFramework } from '@kit.CryptoArchitectureKit';
import { util } from '@kit.ArkTS';

export class RFBCredentials {
  account: string = '';
  password: string = '';
  constructor(account: string = '', password: string = '') { this.account = account; this.password = password; }
}

export class RFBARDReply {
  sealed: Uint8Array = new Uint8Array(0);
  publicKey: Uint8Array = new Uint8Array(0);
  constructor(sealed: Uint8Array, publicKey: Uint8Array) { this.sealed = sealed; this.publicKey = publicKey; }
}

/** Pre-warmed ARD Diffie-Hellman key-exchange state ready for credential sealing (#7858). */
export class ARDExchangeState {
  publicKey: Uint8Array;
  shared: Uint8Array;
  private cleared: boolean = false;

  constructor(publicKey: Uint8Array, shared: Uint8Array) {
    this.publicKey = publicKey;
    this.shared = shared;
  }

  get isCleared(): boolean {
    return this.cleared;
  }

  clear(): void {
    this.cleared = true;
    this.shared.fill(0);
  }
}

function modPowBigInt(base: bigint, exponent: bigint, modulus: bigint): bigint {
  if (modulus <= 1n) return 0n;
  let result = 1n;
  let b = base % modulus;
  let e = exponent;
  while (e > 0n) {
    if ((e & 1n) === 1n) result = (result * b) % modulus;
    e >>= 1n;
    if (e > 0n) b = (b * b) % modulus;
  }
  return result;
}

function unsignedValue(bytes: Uint8Array): bigint {
  return BigInt('0x' + Array.from(bytes).map((byte: number): string => byte.toString(16).padStart(2, '0')).join(''));
}

function publicKeyBytes(value: bigint, width: number): Uint8Array {
  const hex: string = value.toString(16).padStart(width * 2, '0');
  if (hex.length !== width * 2) throw new Error('rfb_crypto');
  const bytes = new Uint8Array(width);
  for (let index: number = 0; index < width; index++) bytes[index] = parseInt(hex.slice(index * 2, index * 2 + 2), 16);
  return bytes;
}

const DES_IP: readonly number[] = [
  58, 50, 42, 34, 26, 18, 10, 2,
  60, 52, 44, 36, 28, 20, 12, 4,
  62, 54, 46, 38, 30, 22, 14, 6,
  64, 56, 48, 40, 32, 24, 16, 8,
  57, 49, 41, 33, 25, 17, 9, 1,
  59, 51, 43, 35, 27, 19, 11, 3,
  61, 53, 45, 37, 29, 21, 13, 5,
  63, 55, 47, 39, 31, 23, 15, 7
];

const DES_FP: readonly number[] = [
  40, 8, 48, 16, 56, 24, 64, 32,
  39, 7, 47, 15, 55, 23, 63, 31,
  38, 6, 46, 14, 54, 22, 62, 30,
  37, 5, 45, 13, 53, 21, 61, 29,
  36, 4, 44, 12, 52, 20, 60, 28,
  35, 3, 43, 11, 51, 19, 59, 27,
  34, 2, 42, 10, 50, 18, 58, 26,
  33, 1, 41, 9, 49, 17, 57, 25
];

const DES_PC1: readonly number[] = [
  57, 49, 41, 33, 25, 17, 9,
  1, 58, 50, 42, 34, 26, 18,
  10, 2, 59, 51, 43, 35, 27,
  19, 11, 3, 60, 52, 44, 36,
  63, 55, 47, 39, 31, 23, 15,
  7, 62, 54, 46, 38, 30, 22,
  14, 6, 61, 53, 45, 37, 29,
  21, 13, 5, 28, 20, 12, 4
];

const DES_PC2: readonly number[] = [
  14, 17, 11, 24, 1, 5,
  3, 28, 15, 6, 21, 10,
  23, 19, 12, 4, 26, 8,
  16, 7, 27, 20, 13, 2,
  41, 52, 31, 37, 47, 55,
  30, 40, 51, 45, 33, 48,
  44, 49, 39, 56, 34, 53,
  46, 42, 50, 36, 29, 32
];

const DES_SHIFTS: readonly number[] = [
  1, 1, 2, 2, 2, 2, 2, 2, 1, 2, 2, 2, 2, 2, 2, 1
];

const DES_E: readonly number[] = [
  32, 1, 2, 3, 4, 5,
  4, 5, 6, 7, 8, 9,
  8, 9, 10, 11, 12, 13,
  12, 13, 14, 15, 16, 17,
  16, 17, 18, 19, 20, 21,
  20, 21, 22, 23, 24, 25,
  24, 25, 26, 27, 28, 29,
  28, 29, 30, 31, 32, 1
];

const DES_P: readonly number[] = [
  16, 7, 20, 21,
  29, 12, 28, 17,
  1, 15, 23, 26,
  5, 18, 31, 10,
  2, 8, 24, 14,
  32, 27, 3, 9,
  19, 13, 30, 6,
  22, 11, 4, 25
];

const DES_SBOX: readonly (readonly number[])[] = [
  [
    14, 4, 13, 1, 2, 15, 11, 8, 3, 10, 6, 12, 5, 9, 0, 7,
    0, 15, 7, 4, 14, 2, 13, 1, 10, 6, 12, 11, 9, 5, 3, 8,
    4, 1, 14, 8, 13, 6, 2, 11, 15, 12, 9, 7, 3, 10, 5, 0,
    15, 12, 8, 2, 4, 9, 1, 7, 5, 11, 3, 14, 10, 0, 6, 13
  ],
  [
    15, 1, 8, 14, 6, 11, 3, 4, 9, 7, 2, 13, 12, 0, 5, 10,
    3, 13, 4, 7, 15, 2, 8, 14, 12, 0, 1, 10, 6, 9, 11, 5,
    0, 14, 7, 11, 10, 4, 13, 1, 5, 8, 12, 6, 9, 3, 2, 15,
    13, 8, 10, 1, 3, 15, 4, 2, 11, 6, 7, 12, 0, 5, 14, 9
  ],
  [
    10, 0, 9, 14, 6, 3, 15, 5, 1, 13, 12, 7, 11, 4, 2, 8,
    13, 7, 0, 9, 3, 4, 6, 10, 2, 8, 5, 14, 12, 11, 15, 1,
    13, 6, 4, 9, 8, 15, 3, 0, 11, 1, 2, 12, 5, 10, 14, 7,
    1, 10, 13, 0, 6, 9, 8, 7, 4, 15, 14, 3, 11, 5, 2, 12
  ],
  [
    7, 13, 14, 3, 0, 6, 9, 10, 1, 2, 8, 5, 11, 12, 4, 15,
    13, 8, 11, 5, 6, 15, 0, 3, 4, 7, 2, 12, 1, 10, 14, 9,
    10, 6, 9, 0, 12, 11, 7, 13, 15, 1, 3, 14, 5, 2, 8, 4,
    3, 15, 0, 6, 10, 1, 13, 8, 9, 4, 5, 11, 12, 7, 2, 14
  ],
  [
    2, 12, 4, 1, 7, 10, 11, 6, 8, 5, 3, 15, 13, 0, 14, 9,
    14, 11, 2, 12, 4, 7, 13, 1, 5, 0, 15, 10, 3, 9, 8, 6,
    4, 2, 1, 11, 10, 13, 7, 8, 15, 9, 12, 5, 6, 3, 0, 14,
    11, 8, 12, 7, 1, 14, 2, 13, 6, 15, 0, 9, 10, 4, 5, 3
  ],
  [
    12, 1, 10, 15, 9, 2, 6, 8, 0, 13, 3, 4, 14, 7, 5, 11,
    10, 15, 4, 2, 7, 12, 9, 5, 6, 1, 13, 14, 0, 11, 3, 8,
    9, 14, 15, 5, 2, 8, 12, 3, 7, 0, 4, 10, 1, 13, 11, 6,
    4, 3, 2, 12, 9, 5, 15, 10, 11, 14, 1, 7, 6, 0, 8, 13
  ],
  [
    4, 11, 2, 14, 15, 0, 8, 13, 3, 12, 9, 7, 5, 10, 6, 1,
    13, 0, 11, 7, 4, 9, 1, 10, 14, 3, 5, 12, 2, 15, 8, 6,
    1, 4, 11, 13, 12, 3, 7, 14, 10, 15, 6, 8, 0, 5, 9, 2,
    6, 11, 13, 8, 1, 4, 10, 7, 9, 5, 0, 15, 14, 2, 3, 12
  ],
  [
    13, 2, 8, 4, 6, 15, 11, 1, 10, 9, 3, 14, 5, 0, 12, 7,
    1, 15, 13, 8, 10, 3, 7, 4, 12, 5, 6, 11, 0, 14, 9, 2,
    7, 11, 4, 1, 9, 12, 14, 2, 0, 6, 10, 13, 15, 3, 5, 8,
    2, 1, 14, 7, 4, 10, 8, 13, 15, 12, 9, 0, 3, 5, 6, 11
  ]
];

function desBit(bytes: Uint8Array, oneBasedPos: number): number {
  const zeroBased = oneBasedPos - 1;
  return (bytes[zeroBased >>> 3] >>> (7 - (zeroBased & 7))) & 1;
}

function encodeUtf8(text: string): Uint8Array {
  const bytes: number[] = [];
  for (let i = 0; i < text.length; i++) {
    let cp = text.charCodeAt(i);
    if (cp >= 0xd800 && cp <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        cp = 0x10000 + ((cp - 0xd800) << 10) + (next - 0xdc00);
        i++;
      }
    }
    if (cp < 0x80) bytes.push(cp);
    else if (cp < 0x800) bytes.push(0xc0 | (cp >> 6), 0x80 | (cp & 0x3f));
    else if (cp < 0x10000) bytes.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
    else bytes.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f));
  }
  return new Uint8Array(bytes);
}

function desSchedule(key: Uint8Array): Uint32Array {
  // 16 subkeys, stored as two 24-bit words per round: [hi24, lo24]
  const subkeys = new Uint32Array(32);
  let c = 0;
  let d = 0;
  for (let i = 0; i < 28; i++) {
    c = ((c << 1) | desBit(key, DES_PC1[i])) >>> 0;
    d = ((d << 1) | desBit(key, DES_PC1[28 + i])) >>> 0;
  }
  for (let round = 0; round < 16; round++) {
    const shift = DES_SHIFTS[round];
    c = (((c << shift) | (c >>> (28 - shift))) & 0x0fffffff) >>> 0;
    d = (((d << shift) | (d >>> (28 - shift))) & 0x0fffffff) >>> 0;
    let hi = 0;
    let lo = 0;
    for (let i = 0; i < 24; i++) {
      const pHi = DES_PC2[i];
      const bitHi = pHi <= 28 ? ((c >>> (28 - pHi)) & 1) : ((d >>> (56 - pHi)) & 1);
      hi = ((hi << 1) | bitHi) >>> 0;
      const pLo = DES_PC2[24 + i];
      const bitLo = pLo <= 28 ? ((c >>> (28 - pLo)) & 1) : ((d >>> (56 - pLo)) & 1);
      lo = ((lo << 1) | bitLo) >>> 0;
    }
    subkeys[round * 2] = hi;
    subkeys[round * 2 + 1] = lo;
  }
  return subkeys;
}

function desFeistel(r: number, keyHi: number, keyLo: number): number {
  let eHi = 0;
  let eLo = 0;
  for (let i = 0; i < 24; i++) {
    eHi = ((eHi << 1) | ((r >>> (32 - DES_E[i])) & 1)) >>> 0;
    eLo = ((eLo << 1) | ((r >>> (32 - DES_E[24 + i])) & 1)) >>> 0;
  }
  const xHi = (eHi ^ keyHi) >>> 0;
  const xLo = (eLo ^ keyLo) >>> 0;
  let sOut = 0;
  for (let box = 0; box < 8; box++) {
    const chunk = box < 4
      ? ((xHi >>> ((3 - box) * 6)) & 0x3f)
      : ((xLo >>> ((7 - box) * 6)) & 0x3f);
    const row = ((chunk & 0x20) >>> 4) | (chunk & 0x01);
    const col = (chunk >>> 1) & 0x0f;
    sOut = ((sOut << 4) | DES_SBOX[box][row * 16 + col]) >>> 0;
  }
  let pOut = 0;
  for (let i = 0; i < 32; i++) {
    pOut = ((pOut << 1) | ((sOut >>> (32 - DES_P[i])) & 1)) >>> 0;
  }
  return pOut >>> 0;
}

function desEncryptWithSchedule(block: Uint8Array, offset: number, subkeys: Uint32Array, out: Uint8Array, outOffset: number): void {
  const slice = block.subarray(offset, offset + 8);
  let left = 0;
  let right = 0;
  for (let i = 0; i < 32; i++) {
    left = ((left << 1) | desBit(slice, DES_IP[i])) >>> 0;
    right = ((right << 1) | desBit(slice, DES_IP[32 + i])) >>> 0;
  }
  for (let round = 0; round < 16; round++) {
    const nextRight = (left ^ desFeistel(right, subkeys[round * 2], subkeys[round * 2 + 1])) >>> 0;
    left = right;
    right = nextRight;
  }
  // Pre-output swaps L16 and R16 -> R16 || L16
  const preHi = right;
  const preLo = left;
  for (let byteIdx = 0; byteIdx < 8; byteIdx++) {
    let byteVal = 0;
    for (let bitIdx = 0; bitIdx < 8; bitIdx++) {
      const pos = DES_FP[byteIdx * 8 + bitIdx];
      const bit = pos <= 32 ? ((preHi >>> (32 - pos)) & 1) : ((preLo >>> (64 - pos)) & 1);
      byteVal = (byteVal << 1) | bit;
    }
    out[outOffset + byteIdx] = byteVal;
  }
}

/** Security types and credential encodings used by the Apple RFB client. */
export class RFBAuth {
  static readonly none: number = 1;
  static readonly vncAuth: number = 2;
  static readonly veNCrypt: number = 19;
  static readonly securityARD: number = 30;
  static readonly plain: number = 256;
  static readonly maxPrimeBytes: number = 512;
  static readonly preferred: number[] = [RFBAuth.securityARD, RFBAuth.veNCrypt, RFBAuth.vncAuth, RFBAuth.none];

  static randomPairBytes(): Uint8Array | undefined {
    try {
      const rnd = cryptoFramework?.createRandom?.();
      if (rnd && typeof rnd.generateRandomSync === 'function') {
        return rnd.generateRandomSync(16).data;
      }
    } catch (_) { /* Fallback to pure-TS generator in host tests. */ }
    return undefined;
  }

  static be32(value: number): Uint8Array {
    return new Uint8Array([(value >>> 24) & 255, (value >>> 16) & 255, (value >>> 8) & 255, value & 255]);
  }

  /** Reverses bit order of an 8-bit byte (0x01 -> 0x80), matching RFB Type 2 key derivation. */
  static reversedBits(byte: number): number {
    let b = byte & 0xff;
    let r = 0;
    for (let i = 0; i < 8; i++) {
      r = (r << 1) | (b & 1);
      b >>>= 1;
    }
    return r & 0xff;
  }

  /** Encrypts a single 8-byte block under an 8-byte DES key (FIPS 46-3 DES-ECB). */
  static desEncryptBlock(block: Uint8Array, key: Uint8Array): Uint8Array {
    if (block.length !== 8 || key.length !== 8) throw new Error('rfb_crypto');
    const subkeys = desSchedule(key);
    const out = new Uint8Array(8);
    try {
      desEncryptWithSchedule(block, 0, subkeys, out, 0);
      return out;
    } finally {
      subkeys.fill(0);
    }
  }

  /** Derives the RFB Type 2 8-byte DES key: first 8 UTF-8 bytes of password, NUL-padded, each byte bit-reversed. */
  static vncKey(password: string): Uint8Array {
    const raw = encodeUtf8(password);
    const key = new Uint8Array(8);
    try {
      const limit = Math.min(8, raw.length);
      for (let i = 0; i < limit; i++) {
        key[i] = RFBAuth.reversedBits(raw[i]);
      }
      return key;
    } finally {
      raw.fill(0);
    }
  }

  /**
   * VNC Authentication (RFB Security Type 2) challenge-response:
   * encrypts the server's 16-byte challenge with DES-ECB under the bit-reversed 8-byte password key.
   */
  static vncResponse(challenge: Uint8Array, password: string): Uint8Array {
    if (challenge.length !== 16) throw new Error('rfb_crypto');
    const key = RFBAuth.vncKey(password);
    const subkeys = desSchedule(key);
    const out = new Uint8Array(16);
    try {
      desEncryptWithSchedule(challenge, 0, subkeys, out, 0);
      desEncryptWithSchedule(challenge, 8, subkeys, out, 8);
      return out;
    } finally {
      key.fill(0);
      subkeys.fill(0);
    }
  }

  static plainCredentials(account: string, password: string): Uint8Array {
    const encoder = new util.TextEncoder();
    const user: Uint8Array = encoder.encodeInto(account);
    const pass: Uint8Array = encoder.encodeInto(password);
    const out = new Uint8Array(8 + user.length + pass.length);
    out.set(RFBAuth.be32(user.length), 0);
    out.set(RFBAuth.be32(pass.length), 4);
    out.set(user, 8);
    out.set(pass, 8 + user.length);
    user.fill(0);
    pass.fill(0);
    return out;
  }

  /**
   * Starts the ARD Diffie-Hellman key exchange asynchronously as soon as server parameters arrive (#7858),
   * allowing 4096-bit DH exponentiations to complete while waiting for user credentials.
   */
  static async beginARDExchange(
    generator: Uint8Array,
    prime: Uint8Array,
    serverKey: Uint8Array,
    privateKey?: Uint8Array
  ): Promise<ARDExchangeState> {
    if (prime.length < 1 || prime.length > RFBAuth.maxPrimeBytes || (prime[prime.length - 1] & 1) !== 1 ||
      generator.length < 1 || generator.length > 4 || serverKey.length !== prime.length) {
      throw new Error('rfb_crypto');
    }
    if (privateKey !== undefined && privateKey.length === 0) {
      throw new Error('rfb_crypto');
    }
    const p = unsignedValue(prime);
    const g = unsignedValue(generator);
    // Screen Sharing supplies its own DH group. Keep the large exponentiations in the async native provider.
    const params: cryptoFramework.DHCommonParamsSpec = {
      algName: 'DH',
      specType: cryptoFramework.AsyKeySpecType.COMMON_PARAMS_SPEC,
      p,
      g,
      l: 0
    };
    const peerSpec: cryptoFramework.DHPubKeySpec = {
      algName: 'DH',
      specType: cryptoFramework.AsyKeySpecType.PUBLIC_KEY_SPEC,
      params,
      pk: unsignedValue(serverKey)
    };
    const peer = await cryptoFramework.createAsyKeyGeneratorBySpec(peerSpec).generatePubKey();
    let pair: cryptoFramework.KeyPair;
    if (privateKey !== undefined) {
      const sk = unsignedValue(privateKey);
      const pk = modPowBigInt(g, sk, p);
      const keyPairSpec: cryptoFramework.DHKeyPairSpec = {
        algName: 'DH',
        specType: cryptoFramework.AsyKeySpecType.KEY_PAIR_SPEC,
        params,
        sk,
        pk
      };
      pair = await cryptoFramework.createAsyKeyGeneratorBySpec(keyPairSpec).generateKeyPair();
    } else {
      pair = await cryptoFramework.createAsyKeyGeneratorBySpec(params).generateKeyPair();
    }
    const shared = new Uint8Array(prime.length);
    try {
      const secret = await cryptoFramework.createKeyAgreement('DH').generateSecret(pair.priKey, peer);
      try {
        if (!secret.data.length || secret.data.length > shared.length) throw new Error('rfb_crypto');
        shared.set(secret.data, shared.length - secret.data.length);
      } finally {
        secret.data.fill(0);
      }
      const publicValue = pair.pubKey.getAsyKeySpec(cryptoFramework.AsyKeySpecItem.DH_PK_BN) as bigint;
      return new ARDExchangeState(publicKeyBytes(publicValue, prime.length), shared);
    } catch (error) {
      shared.fill(0);
      throw error as Error;
    } finally {
      pair.priKey.clearMem();
    }
  }

  /** Completes ARD authentication in sub-millisecond MD5 + AES-128-ECB once credentials are provided, zeroing secrets. */
  static async sealARDWithExchange(
    exchange: ARDExchangeState,
    account: string,
    password: string,
    fill?: Uint8Array
  ): Promise<RFBARDReply> {
    if (exchange.isCleared || !exchange.shared.length) throw new Error('rfb_crypto');
    if (fill !== undefined && fill.length !== 128) throw new Error('rfb_crypto');
    try {
      const padding = fill ? new Uint8Array(fill) : (await cryptoFramework.createRandom().generateRandom(128)).data;
      const sealed = await RFBAuth.sealARD(exchange.shared, account, password, padding);
      return new RFBARDReply(sealed, exchange.publicKey);
    } finally {
      exchange.clear();
    }
  }

  static async ard(
    generator: Uint8Array,
    prime: Uint8Array,
    serverKey: Uint8Array,
    account: string,
    password: string,
    privateKey?: Uint8Array,
    fill?: Uint8Array
  ): Promise<RFBARDReply> {
    const exchange = await RFBAuth.beginARDExchange(generator, prime, serverKey, privateKey);
    return await RFBAuth.sealARDWithExchange(exchange, account, password, fill);
  }

  static async sealARD(shared: Uint8Array, account: string, password: string, block: Uint8Array): Promise<Uint8Array> {
    if (block.length !== 128) throw new Error('rfb_crypto');
    const digest = cryptoFramework.createMd('MD5');
    await digest.update({ data: shared });
    const keyBytes = (await digest.digest()).data;
    const encoder = new util.TextEncoder();
    const user = encoder.encodeInto(account);
    const pass = encoder.encodeInto(password);
    try {
      block.set(user.subarray(0, 63), 0);
      block[Math.min(user.length, 63)] = 0;
      block.set(pass.subarray(0, 63), 64);
      block[64 + Math.min(pass.length, 63)] = 0;
      const key = await cryptoFramework.createSymKeyGenerator('AES128').convertKey({ data: keyBytes });
      try {
        const cipher = cryptoFramework.createCipher('AES128|ECB|NoPadding');
        await cipher.init(cryptoFramework.CryptoMode.ENCRYPT_MODE, key, null);
        return (await cipher.doFinal({ data: block })).data;
      } finally { key.clearMem(); }
    } finally {
      keyBytes.fill(0); block.fill(0); user.fill(0); pass.fill(0);
    }
  }
}
