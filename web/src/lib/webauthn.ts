// Passkey (WebAuthn, H20) browser-side plumbing: the server hands back
// challenge/options JSON with byte fields as base64url strings (see
// go-webauthn's protocol.URLEncodedBase64), which have to become
// ArrayBuffers before navigator.credentials.create()/get() will accept
// them, and the resulting PublicKeyCredential has to go back the other
// way. No external library -- this is the same handful of conversions
// every WebAuthn client needs, small enough to own directly.

function b64urlToBuf(s: string): ArrayBuffer {
  const padded = s.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(s.length / 4) * 4, '=')
  const bin = atob(padded)
  const buf = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) buf[i] = bin.charCodeAt(i)
  return buf.buffer
}

function bufToB64url(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf)
  let bin = ''
  for (const b of bytes) bin += String.fromCharCode(b)
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function isWebAuthnSupported(): boolean {
  return typeof window !== 'undefined' && !!window.PublicKeyCredential && !!navigator.credentials
}

/** Converts the server's registration options (from /passkeys/register/begin)
 * into what navigator.credentials.create() expects. */
export function decodeCreationOptions(options: any): CredentialCreationOptions {
  const publicKey = { ...options }
  publicKey.challenge = b64urlToBuf(options.challenge)
  publicKey.user = { ...options.user, id: b64urlToBuf(options.user.id) }
  if (Array.isArray(options.excludeCredentials)) {
    publicKey.excludeCredentials = options.excludeCredentials.map((c: any) => ({ ...c, id: b64urlToBuf(c.id) }))
  }
  return { publicKey }
}

/** Converts the server's login options (from /login/passkey/begin) into
 * what navigator.credentials.get() expects. */
export function decodeRequestOptions(options: any): CredentialRequestOptions {
  const publicKey = { ...options }
  publicKey.challenge = b64urlToBuf(options.challenge)
  if (Array.isArray(options.allowCredentials)) {
    publicKey.allowCredentials = options.allowCredentials.map((c: any) => ({ ...c, id: b64urlToBuf(c.id) }))
  }
  return { publicKey }
}

/** Serializes a freshly-created credential back into the JSON shape the
 * server's go-webauthn parser expects. */
export function encodeCreatedCredential(cred: PublicKeyCredential): unknown {
  const response = cred.response as AuthenticatorAttestationResponse
  return {
    id: cred.id,
    rawId: bufToB64url(cred.rawId),
    type: cred.type,
    response: {
      attestationObject: bufToB64url(response.attestationObject),
      clientDataJSON: bufToB64url(response.clientDataJSON),
    },
  }
}

/** Serializes a login assertion back into the JSON shape the server's
 * go-webauthn parser expects. */
export function encodeAssertion(cred: PublicKeyCredential): unknown {
  const response = cred.response as AuthenticatorAssertionResponse
  return {
    id: cred.id,
    rawId: bufToB64url(cred.rawId),
    type: cred.type,
    response: {
      authenticatorData: bufToB64url(response.authenticatorData),
      clientDataJSON: bufToB64url(response.clientDataJSON),
      signature: bufToB64url(response.signature),
      userHandle: response.userHandle ? bufToB64url(response.userHandle) : undefined,
    },
  }
}
