// Stores the local ECDH CryptoKeyPair in IndexedDB, keyed by username --
// CryptoKey objects are structured-cloneable, so IndexedDB can hold them
// directly without ever exporting raw key bytes to a string/buffer that a
// bug (or XSS) could more easily exfiltrate. This is the ONLY place the
// private key lives; it's never sent to the server and never leaves the
// browser.
const DB_NAME = 'p2pcalls-e2e'
const STORE = 'keypairs'

function openDB(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB_NAME, 1)
    req.onupgradeneeded = () => {
      req.result.createObjectStore(STORE)
    }
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

export async function loadKeyPair(username: string): Promise<CryptoKeyPair | undefined> {
  const db = await openDB()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE, 'readonly')
    const req = tx.objectStore(STORE).get(username)
    req.onsuccess = () => resolve(req.result as CryptoKeyPair | undefined)
    req.onerror = () => reject(req.error)
  })
}

export async function saveKeyPair(username: string, keyPair: CryptoKeyPair): Promise<void> {
  const db = await openDB()
  return new Promise((resolve, reject) => {
    const tx = db.transaction(STORE, 'readwrite')
    tx.objectStore(STORE).put(keyPair, username)
    tx.oncomplete = () => resolve()
    tx.onerror = () => reject(tx.error)
  })
}
