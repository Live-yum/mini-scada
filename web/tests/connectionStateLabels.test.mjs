import {expect,test} from 'vitest'
import {connectionReasonLabel,connectionStateLabel} from '../src/shared/presentation/connectionStateLabels'

test('protocol evidence and its failure are described in both event views without displaying arbitrary reasons',()=>{
 expect(connectionStateLabel('connected')).toBe('已连接')
 expect(connectionStateLabel('toString')).toBe('未知')
 expect(connectionReasonLabel('mqtt_subscription_ready')).toContain('订阅')
 expect(connectionReasonLabel('modbus_tcp_no_reply')).toContain('端点无应答')
 expect(connectionReasonLabel('opcua_transport_unavailable')).toContain('传输不可用')
 expect(connectionReasonLabel('unexpected SDK details')).toBe('其他')
 expect(connectionReasonLabel('')).toBe('—')
})
