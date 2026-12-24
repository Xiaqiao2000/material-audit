import type { BoxKeyPair } from 'tweetnacl'
import { requestData } from '@/api/http'

type TweetNaclModule = typeof import('tweetnacl')

const PASSWORD_CHALLENGE_ENDPOINT = '/api/auth/password-challenge'
const CHALLENGE_BYTE_LENGTH = 24
const PUBLIC_KEY_BYTE_LENGTH = 32
const BASE64_CHUNK_SIZE = 0x8000
const RANDOM_BYTES_CHUNK_SIZE = 65536
const CANONICAL_BASE64_PATTERN = /^[A-Za-z0-9+/]+={0,2}$/

let naclPromise: Promise<TweetNaclModule> | null = null

async function loadTweetNacl(): Promise<TweetNaclModule> {
  if (!naclPromise) {
    naclPromise = import('tweetnacl')
      .then((mod) => (mod.default ?? mod) as TweetNaclModule)
      .catch((err) => {
        naclPromise = null
        throw err
      })
  }
  return naclPromise
}

export interface PasswordChallengePayload {
  challenge: string
  server_public_key: string
}

export interface PasswordEnvelope {
  username?: string
  challenge: string
  client_public_key: string
  ciphertext: string
}

export interface EncryptPasswordEnvelopeInput {
  challenge: string
  serverPublicKey: string
  method: 'POST' | 'PUT'
  url: string
  body: Record<string, unknown>
}

export interface EncryptedPasswordRequestConfig {
  method: 'POST' | 'PUT'
  url: string
  data: Record<string, unknown>
  timeout?: number
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) {
    return false
  }
  const proto = Object.getPrototypeOf(value)
  return proto === Object.prototype || proto === null
}

function assertCsprngAvailable(): Crypto {
  const cryptoObj = globalThis.crypto
  if (!cryptoObj || typeof cryptoObj.getRandomValues !== 'function') {
    throw new Error('当前浏览器环境不支持安全随机数生成，无法加密密码，已终止提交')
  }
  return cryptoObj
}

function fillSecureRandomBytes(target: Uint8Array, length: number): void {
  const cryptoObj = assertCsprngAvailable()
  const tmp = new Uint8Array(length)
  try {
    for (let offset = 0; offset < length; offset += RANDOM_BYTES_CHUNK_SIZE) {
      const chunkLength = Math.min(RANDOM_BYTES_CHUNK_SIZE, length - offset)
      cryptoObj.getRandomValues(tmp.subarray(offset, offset + chunkLength))
    }
    for (let i = 0; i < length; i += 1) {
      target[i] = tmp[i]
    }
  } catch (err) {
    if (err instanceof Error && err.message.includes('安全随机数')) {
      throw err
    }
    throw new Error('安全随机数生成失败，无法加密密码，已终止提交')
  } finally {
    tmp.fill(0)
  }
}

function configureSecurePrng(nacl: TweetNaclModule): void {
  assertCsprngAvailable()
  nacl.setPRNG((target, length) => {
    fillSecureRandomBytes(target, length)
  })
}

export function encodeBase64(bytes: Uint8Array): string {
  let binary = ''
  for (let offset = 0; offset < bytes.length; offset += BASE64_CHUNK_SIZE) {
    const end = Math.min(offset + BASE64_CHUNK_SIZE, bytes.length)
    let chunk = ''
    for (let i = offset; i < end; i += 1) {
      chunk += String.fromCharCode(bytes[i])
    }
    binary += chunk
  }
  return btoa(binary)
}

export function decodeCanonicalBase64(
  encoded: unknown,
  expectedLength: number,
  fieldLabel: string,
): Uint8Array {
  if (
    typeof encoded !== 'string' ||
    encoded.length === 0 ||
    encoded.length % 4 !== 0 ||
    !CANONICAL_BASE64_PATTERN.test(encoded)
  ) {
    throw new Error(`密码加密挑战参数（${fieldLabel}）格式无效，已拒绝提交，请稍后重试`)
  }

  let binary: string
  try {
    binary = atob(encoded)
  } catch {
    throw new Error(`密码加密挑战参数（${fieldLabel}）解码失败，已拒绝提交，请稍后重试`)
  }

  if (expectedLength > 0 && binary.length !== expectedLength) {
    throw new Error(`密码加密挑战参数（${fieldLabel}）长度异常，已拒绝提交，请稍后重试`)
  }

  const bytes = new Uint8Array(binary.length)
  for (let i = 0; i < binary.length; i += 1) {
    bytes[i] = binary.charCodeAt(i)
  }

  if (encodeBase64(bytes) !== encoded) {
    throw new Error(`密码加密挑战参数（${fieldLabel}）非规范编码，已拒绝提交，请稍后重试`)
  }

  return bytes
}

function buildPasswordAction(method: 'POST' | 'PUT', url: string): string {
  let pathname = url.trim()
  if (/^https?:\/\//i.test(pathname)) {
    try {
      pathname = new URL(pathname).pathname
    } catch {
      throw new Error('密码加密请求地址无效，已终止提交')
    }
  } else {
    pathname = pathname.split(/[?#]/, 1)[0] || ''
  }

  if (!pathname.startsWith('/')) {
    throw new Error('密码加密请求路径无效，已终止提交')
  }

  let decodedPath: string
  try {
    decodedPath = decodeURIComponent(pathname)
  } catch {
    throw new Error('密码加密请求路径编码无效，已终止提交')
  }

  return `${method.toUpperCase()} ${decodedPath}`
}

export async function fetchPasswordChallenge(timeout?: number): Promise<PasswordChallengePayload> {
  const data = await requestData<Partial<PasswordChallengePayload>>({
    method: 'GET',
    url: PASSWORD_CHALLENGE_ENDPOINT,
    headers: {
      'Cache-Control': 'no-store',
    },
    ...(timeout !== undefined ? { timeout } : {}),
  })

  if (!data || typeof data !== 'object') {
    throw new Error('密码加密挑战响应无效，已拒绝提交，请稍后重试')
  }

  decodeCanonicalBase64(data.challenge, CHALLENGE_BYTE_LENGTH, 'challenge')
  const serverPublicKeyBytes = decodeCanonicalBase64(
    data.server_public_key,
    PUBLIC_KEY_BYTE_LENGTH,
    'server_public_key',
  )
  if (!serverPublicKeyBytes.some((byte) => byte !== 0)) {
    throw new Error('密码加密服务端公钥无效，已拒绝提交，请稍后重试')
  }

  return {
    challenge: data.challenge as string,
    server_public_key: data.server_public_key as string,
  }
}

export async function encryptPasswordEnvelope(
  input: EncryptPasswordEnvelopeInput,
): Promise<PasswordEnvelope> {
  if (!isPlainObject(input.body)) {
    throw new Error('密码请求参数格式无效，已终止提交')
  }
  const { username, ...body } = input.body
  if (username !== undefined && typeof username !== 'string') {
    throw new Error('用户名格式无效，已终止提交')
  }

  const nonceBytes = decodeCanonicalBase64(input.challenge, CHALLENGE_BYTE_LENGTH, 'challenge')
  const serverPublicKeyBytes = decodeCanonicalBase64(
    input.serverPublicKey,
    PUBLIC_KEY_BYTE_LENGTH,
    'server_public_key',
  )
  if (!serverPublicKeyBytes.some((byte) => byte !== 0)) {
    throw new Error('密码加密服务端公钥无效，已拒绝提交，请稍后重试')
  }

  const action = buildPasswordAction(input.method, input.url)
  const nacl = await loadTweetNacl()
  configureSecurePrng(nacl)

  let clientKeyPair: BoxKeyPair | null = null
  let plaintextBytes: Uint8Array | null = null

  try {
    clientKeyPair = nacl.box.keyPair()
    const encoder = new TextEncoder()
    const innerJson = JSON.stringify({
      challenge: input.challenge,
      action,
      username_hash: username === undefined ? undefined : encodeBase64(nacl.hash(encoder.encode(username))),
      body,
    })
    plaintextBytes = encoder.encode(innerJson)
    const ciphertextBytes = nacl.box(
      plaintextBytes,
      nonceBytes,
      serverPublicKeyBytes,
      clientKeyPair.secretKey,
    )

    return {
      ...(username === undefined ? {} : { username }),
      challenge: input.challenge,
      client_public_key: encodeBase64(clientKeyPair.publicKey),
      ciphertext: encodeBase64(ciphertextBytes),
    }
  } finally {
    clientKeyPair?.secretKey.fill(0)
    plaintextBytes?.fill(0)
  }
}

export async function requestEncryptedPasswordData<T>(
  config: EncryptedPasswordRequestConfig,
): Promise<T> {
  if (!isPlainObject(config.data)) {
    throw new Error('密码请求参数格式无效，已终止提交')
  }

  assertCsprngAvailable()

  const [{ challenge, server_public_key }] = await Promise.all([
    fetchPasswordChallenge(config.timeout),
    loadTweetNacl(),
  ])
  const envelope = await encryptPasswordEnvelope({
    challenge,
    serverPublicKey: server_public_key,
    method: config.method,
    url: config.url,
    body: config.data,
  })

  return requestData<T>({
    method: config.method,
    url: config.url,
    data: envelope,
    ...(config.timeout !== undefined ? { timeout: config.timeout } : {}),
  })
}
