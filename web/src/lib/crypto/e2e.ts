// End-to-end encryption for direct messages: ECDH (P-256) key agreement per
// conversation + AES-GCM for the message itself, all via the browser's
// native Web Crypto API -- no external crypto library. The server stores
// and relays ciphertext + nonce only; it never has a key that can decrypt
// either.
//
// Each account has one long-lived ECDH keypair. The public half is
// uploaded to the server (readable by anyone, that's the point). The
// private half is generated and stays in this browser's IndexedDB (see
// keystore.ts) -- there's no backup/sync/multi-device story here: losing
// the browser's storage (clearing site data, switching browsers) loses the
// key, and with it the ability to read past messages. Acceptable for a
// small friends-group app; a real multi-device story would need a very
// different design (e.g. per-device keys + re-encrypting to new devices).
import { api } from '../api/client'
import { loadKeyPair, saveKeyPair } from './keystore'

const CURVE = 'P-256'

let cachedKeyPair: CryptoKeyPair | undefined
let cachedUsername: string | undefined

function bufToBase64(buf: ArrayBuffer): string {
  let binary = ''
  for (const byte of new Uint8Array(buf)) binary += String.fromCharCode(byte)
  return btoa(binary)
}

function base64ToBuf(b64: string): ArrayBuffer {
  const binary = atob(b64)
  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i)
  return bytes.buffer
}

async function generateKeyPair(): Promise<CryptoKeyPair> {
  return crypto.subtle.generateKey({ name: 'ECDH', namedCurve: CURVE }, true, ['deriveKey'])
}

/** Loads (or generates, on first use) this account's keypair, and makes
 * sure the server has the current public key. Call once after login. */
export async function ensureKeyPair(username: string, uploadedPublicKey: string): Promise<CryptoKeyPair> {
  if (cachedKeyPair && cachedUsername === username) return cachedKeyPair

  let keyPair = await loadKeyPair(username)
  if (!keyPair) {
    keyPair = await generateKeyPair()
    await saveKeyPair(username, keyPair)
  }

  const publicRaw = await crypto.subtle.exportKey('raw', keyPair.publicKey)
  const publicB64 = bufToBase64(publicRaw)
  if (publicB64 !== uploadedPublicKey) {
    await api.setPublicKey(publicB64)
  }

  cachedKeyPair = keyPair
  cachedUsername = username
  return keyPair
}

async function importPeerPublicKey(base64: string): Promise<CryptoKey> {
  return crypto.subtle.importKey('raw', base64ToBuf(base64), { name: 'ECDH', namedCurve: CURVE }, false, [])
}

async function deriveSharedKey(privateKey: CryptoKey, peerPublicKey: CryptoKey): Promise<CryptoKey> {
  return crypto.subtle.deriveKey(
    { name: 'ECDH', public: peerPublicKey },
    privateKey,
    { name: 'AES-GCM', length: 256 },
    false,
    ['encrypt', 'decrypt'],
  )
}

// A page of secret history shares one derived key. Cache the in-flight
// derivation too so parallel decryptions do not repeat the ECDH operation.
const sharedKeys = new WeakMap<CryptoKey, Map<string, Promise<CryptoKey>>>()

function sharedKeyFor(privateKey: CryptoKey, peerPublicKey: string): Promise<CryptoKey> {
  let peers = sharedKeys.get(privateKey)
  if (!peers) {
    peers = new Map()
    sharedKeys.set(privateKey, peers)
  }
  const cached = peers.get(peerPublicKey)
  if (cached) return cached
  if (peers.size >= 64) peers.delete(peers.keys().next().value!)

  const pending = importPeerPublicKey(peerPublicKey).then(publicKey => deriveSharedKey(privateKey, publicKey))
  peers.set(peerPublicKey, pending)
  void pending.catch(() => {
    if (peers.get(peerPublicKey) === pending) peers.delete(peerPublicKey)
  })
  return pending
}

export interface Encrypted {
  ciphertext: string
  nonce: string
}

export async function encryptMessage(
  privateKey: CryptoKey,
  peerPublicKeyB64: string,
  plaintext: string,
): Promise<Encrypted> {
  const sharedKey = await sharedKeyFor(privateKey, peerPublicKeyB64)
  const iv = crypto.getRandomValues(new Uint8Array(12))
  const encoded = new TextEncoder().encode(plaintext)
  const ciphertext = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, sharedKey, encoded)
  return { ciphertext: bufToBase64(ciphertext), nonce: bufToBase64(iv.buffer) }
}

export async function decryptMessage(
  privateKey: CryptoKey,
  peerPublicKeyB64: string,
  encrypted: Encrypted,
): Promise<string> {
  const sharedKey = await sharedKeyFor(privateKey, peerPublicKeyB64)
  const iv = base64ToBuf(encrypted.nonce)
  const plainBuf = await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, sharedKey, base64ToBuf(encrypted.ciphertext))
  return new TextDecoder().decode(plainBuf)
}

// Same ECDH+AES-GCM scheme as messages, but the ciphertext stays a raw
// ArrayBuffer (not base64) since it's POSTed as the upload body directly --
// base64 would inflate a large file by another third for no reason. Only
// the small nonce needs to travel as text, inside the encrypted message
// envelope that references the upload (see chat.svelte.ts).
export async function encryptFile(
  privateKey: CryptoKey,
  peerPublicKeyB64: string,
  data: ArrayBuffer,
): Promise<{ ciphertext: ArrayBuffer; nonce: string }> {
  const sharedKey = await sharedKeyFor(privateKey, peerPublicKeyB64)
  const iv = crypto.getRandomValues(new Uint8Array(12))
  const ciphertext = await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, sharedKey, data)
  return { ciphertext, nonce: bufToBase64(iv.buffer) }
}

export async function decryptFile(
  privateKey: CryptoKey,
  peerPublicKeyB64: string,
  ciphertext: ArrayBuffer,
  nonceB64: string,
): Promise<ArrayBuffer> {
  const sharedKey = await sharedKeyFor(privateKey, peerPublicKeyB64)
  const iv = base64ToBuf(nonceB64)
  return crypto.subtle.decrypt({ name: 'AES-GCM', iv }, sharedKey, ciphertext)
}

// A native location worker receives one derived key for one active share.
// It never receives the account key or the key used by ordinary messages.
export async function liveLocationKey(privateKey: CryptoKey, peerPublicKey: string, messageId: number): Promise<ArrayBuffer> {
  const publicKey = await importPeerPublicKey(peerPublicKey)
  const hmac = await crypto.subtle.deriveKey(
    { name: 'ECDH', public: publicKey }, privateKey,
    { name: 'HMAC', hash: 'SHA-256', length: 256 }, false, ['sign'],
  )
  return crypto.subtle.sign('HMAC', hmac, new TextEncoder().encode('frunicate:live-location:v2:' + messageId))
}

export async function decryptNativeLocation(privateKey: CryptoKey, peer: string, messageId: number, encrypted: Encrypted) {
  const rawKey = await liveLocationKey(privateKey, peer, messageId)
  const key = await crypto.subtle.importKey('raw', rawKey, { name: 'AES-GCM' }, false, ['decrypt'])
  const plaintext = await crypto.subtle.decrypt({ name: 'AES-GCM', iv: base64ToBuf(encrypted.nonce) }, key,
    base64ToBuf(encrypted.ciphertext.slice(3)))
  return new TextDecoder().decode(plaintext)
}
