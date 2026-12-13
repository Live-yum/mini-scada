const states: Readonly<Record<string,string>> = {
  disabled:'已停用',disconnected:'未连接',connecting:'连接中',connected:'已连接',reconnecting:'重连中',error:'异常',
}

const reasons: Readonly<Record<string,string>> = {
  worker_started:'采集线程启动',sample_ok:'采样正常',read_error:'读取错误',
  configuration_changed:'配置变更',server_shutdown:'服务关闭',sync_failed:'同步失败',
  mqtt_point_limit:'MQTT 测点数量超限',configuration_invalid:'配置无效',credentials_unavailable:'凭据不可用',
  mqtt_subscription_ready:'MQTT 订阅已就绪',mqtt_subscription_unavailable:'MQTT 订阅不可用',
  modbus_tcp_reply:'Modbus TCP 端点已应答',modbus_tcp_no_reply:'Modbus TCP 端点无应答',
  opcua_session_reply:'OPC UA 会话可用',opcua_transport_unavailable:'OPC UA 传输不可用',
}

function label(map:Readonly<Record<string,string>>, value:unknown, fallback:string){
  return typeof value==='string'&&Object.hasOwn(map,value)?map[value]:fallback
}

export function connectionStateLabel(value:unknown){return label(states,value,'未知')}
export function connectionReasonLabel(value:unknown){return value?label(reasons,value,'其他'):'—'}
