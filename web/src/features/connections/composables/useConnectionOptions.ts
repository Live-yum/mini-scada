import { reactive, ref, watch } from 'vue'

export function useConnectionOptions() {
  const defaultNetwork = () => ({ host: '127.0.0.1', port: 502, timeoutMs: 3000, endpoint: 'opc.tcp://127.0.0.1:4840', allowInsecure: false, sampleMode: 'poll' })
  const defaultRTU = () => ({ serialPort: '', baudRate: 9600, dataBits: 8, parity: 'none', stopBits: 1, timeoutMs: 1000, frameDelayMs: 0 })
  const defaultHTTP = () => ({ url: 'https://', method: 'GET', body: '', timeoutMs: 3000, allowInsecure: false, caPem: '' })
  const defaultMQTT = () => ({ broker: 'tcp://127.0.0.1:1883', timeoutMs: 3000, qos: 0, maxPoints: 1000, maxMessagesPerSecond: 1000, allowInsecure: false, caPem: '', clientId: '', keepaliveSec: 60, cleanSession: true })
  const defaultOPCUASecurity = () => ({ mode: 'none', auth:'none', policy:'Basic256Sha256', username:'',password:'',clientKey:'',plain:false, fingerprint: '', clientCertPem: '', serverCrlPem: '', serverCaCertPem: '' })
  const connection = reactive({ name: '', groupName: '', description: '', protocol: '', options: defaultNetwork() })
  const rtuOptions = reactive(defaultRTU())
  const httpOptions = reactive(defaultHTTP())
  const httpHeaders = ref('')
  const httpCidrs = ref('127.0.0.1/32')
  const mqttOptions = reactive(defaultMQTT())
  const opcuaSecurity = reactive(defaultOPCUASecurity())
  watch(()=>opcuaSecurity.auth,(auth)=>{
    if(auth!=='username'){opcuaSecurity.username='';opcuaSecurity.password=''}
    if(auth!=='none' && opcuaSecurity.mode==='none')opcuaSecurity.mode='signAndEncrypt'
    opcuaSecurity.plain=false
  })
  watch(()=>opcuaSecurity.mode,(mode)=>{
    opcuaSecurity.plain=false
    connection.options.allowInsecure=false
    if(mode==='none')opcuaSecurity.clientKey=''
  })
  function clearProtocolOptions() {
    Object.assign(connection.options, defaultNetwork())
    Object.assign(rtuOptions, defaultRTU())
    Object.assign(httpOptions, defaultHTTP())
    Object.assign(mqttOptions, defaultMQTT())
    Object.assign(opcuaSecurity, defaultOPCUASecurity())
    httpHeaders.value = ''; httpCidrs.value = '127.0.0.1/32'
  }
  watch(() => connection.protocol, clearProtocolOptions, { flush: 'sync' })
  // 与后端保密的头名分类保持一致（大小写不敏感）；敏感头的值只写不读，
  // 由主密钥加密保存在连接 secret 列，创建/修改时仅 HTTPS 允许。
  const sensitiveHeaderNames = new Set(['authorization', 'proxy-authorization', 'cookie', 'set-cookie', 'x-api-key', 'api-key', 'apikey', 'x-auth-token', 'x-access-token'])
  const sensitiveHeaderFragments = ['token', 'secret', 'password', 'passwd', 'apikey', 'api-key', 'access-key', 'accesskey', 'private-key', 'privatekey', 'credential', 'auth']
  function isSensitiveHeaderName(name: string) {
    const lower = String(name || '').trim().toLowerCase()
    if (!lower) return false
    if (sensitiveHeaderNames.has(lower)) return true
    return sensitiveHeaderFragments.some(fragment => lower.includes(fragment))
  }
  function parsedHTTPHeaders(): Array<{ name: string; value: string; secret?: boolean }> {
    const value = httpHeaders.value.trim()
    if (!value) return []
    try {
      const parsed: unknown = JSON.parse(value)
      if (!Array.isArray(parsed) || parsed.some(x => !x || typeof x !== 'object')) throw new Error('bad')
      return parsed.map(raw => {
        const item = raw as { name?: unknown; value?: unknown; secret?: unknown }
        const name = String(item.name ?? '').trim()
        if (!name) throw new Error('bad')
        return { name, value: item.value === undefined ? '' : String(item.value), secret: item.secret === true }
      })
    } catch { throw new Error('自定义请求头必须是 JSON 数组，例如 [{"name":"X-ProjectID","value":"iotopo"}]；凭据类头（X-API-KEY、token、secret 等）会加密保存且值不会回显') }
  }
  function validateHTTPHeaders(headers: Array<{ name: string; value?: string; secret?: boolean }>, url: string) {
    const sensitive = headers.filter(h => h.secret || isSensitiveHeaderName(h.name))
    if (sensitive.length && !url.trim().toLowerCase().startsWith('https://')) {
      throw new Error('敏感请求头（' + sensitive.map(h => h.name).join('、') + '）仅允许 HTTPS 连接；请改用 https:// 地址')
    }
    return headers
  }
  function resetCreate(groupName = '') {
    connection.name = ''; connection.groupName = groupName; connection.description = ''; connection.protocol = ''
    clearProtocolOptions()
  }
  function connectionOptions() {
    switch (connection.protocol) {
      case 'simulator': return {}
      case 'modbus_tcp': {
        const {host, port, timeoutMs} = connection.options
        return {host, port, timeoutMs}
      }
      case 'modbus_rtu': return {...rtuOptions}
      case 'mqtt': {
        const {allowInsecure, caPem, ...visible} = mqttOptions
        return {
          ...visible, clientId: visible.clientId.trim(),
          keepaliveSec: Math.max(1, Math.min(3600, Number(visible.keepaliveSec) || 60)),
          ...(visible.broker.startsWith('tcp://') ? {allowInsecure} : {}),
          ...(visible.broker.startsWith('ssl://') && caPem ? {caPem} : {}),
        }
      }
      case 'http': {
        const {allowInsecure, caPem, body, ...visible} = httpOptions
        const secure = visible.url.trim().toLowerCase().startsWith('https://')
        return {
          ...visible, headers: validateHTTPHeaders(parsedHTTPHeaders(), visible.url),
          allowedCidrs: httpCidrs.value.split(',').map(x => x.trim()).filter(Boolean),
          ...(visible.method === 'POST' ? {body} : {}),
          ...(secure && caPem ? {caPem} : {}),
          ...(!secure ? {allowInsecure} : {}),
        }
      }
      case 'opcua': {
        const {endpoint, timeoutMs, sampleMode, allowInsecure} = connection.options
        const o=opcuaSecurity
        const visible = {endpoint,timeoutMs,sampleMode,...(o.auth!=='none'?{authMode:o.auth}:{}),
          ...(o.auth==='username'&&o.mode!=='signAndEncrypt'?{allowUnencryptedPassword:o.plain}:{})}
        if(o.mode==='none')return {...visible,allowInsecure:o.auth==='username'?o.plain:allowInsecure}
        return {...visible,allowInsecure:false,securityMode:o.mode,securityPolicy:o.policy,
          serverCertFingerprint:o.fingerprint.trim().toLowerCase(),clientCertPem:o.clientCertPem,
          serverCrlPem:o.serverCrlPem,serverCaCertPem:o.serverCaCertPem}
      }
      default: throw new Error('请选择协议')
    }
  }

  return { connection, rtuOptions, httpOptions, httpHeaders, httpCidrs, mqttOptions, opcuaSecurity, resetCreate, connectionOptions }
}
