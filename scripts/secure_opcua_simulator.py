
#!/usr/bin/env python3
"""Local Basic256Sha256 + username OPC UA endpoint for Mini SCADA drills.

Generates an isolated self-signed server/client certificate pair on first run.
This is a synthetic test endpoint, not a production OPC UA server and not a
substitute for real CA/CRL distribution or field devices.
"""
import argparse, asyncio, hashlib, json, logging, os, signal, sys
from pathlib import Path
from asyncua import Server, ua
from asyncua.crypto.cert_gen import setup_self_signed_certificate
from asyncua.crypto.permission_rules import User, UserRole
from cryptography import x509
from cryptography.x509.oid import ExtendedKeyUsageOID

class Users:
    def get_user(self, iserver, username=None, password=None, certificate=None):
        if username == 'demo' and password == 'secret':
            return User(role=UserRole.User)
        return None

async def ensure_certs(root):
    root.mkdir(parents=True, exist_ok=True)
    server_key = root / 'server.key.pem'
    server_der = root / 'server.der'
    client_key = root / 'client.key.pem'
    client_der = root / 'client.der'
    if not server_key.exists() or not server_der.exists():
        await setup_self_signed_certificate(server_key, server_der, 'urn:mini-scada:test-server', 'localhost',
            [ExtendedKeyUsageOID.SERVER_AUTH, ExtendedKeyUsageOID.CLIENT_AUTH], {'organizationName': 'MiniSCADA', 'commonName': 'mini-scada-test-server'})
    if not client_key.exists() or not client_der.exists():
        await setup_self_signed_certificate(client_key, client_der, 'urn:mini-scada:test-client', 'localhost',
            [ExtendedKeyUsageOID.SERVER_AUTH, ExtendedKeyUsageOID.CLIENT_AUTH], {'organizationName': 'MiniSCADA', 'commonName': 'mini-scada-test-client'})
    cert = x509.load_der_x509_certificate(server_der.read_bytes())
    info = {
        'namespace': 'urn:mini-scada:secure-demo',
        'serverFingerprint': hashlib.sha256(server_der.read_bytes()).hexdigest(),
        'serverCertPem': cert.public_bytes(encoding=__import__('cryptography.hazmat.primitives.serialization', fromlist=['Encoding']).Encoding.PEM).decode(),
        'clientCertPem': x509.load_der_x509_certificate(client_der.read_bytes()).public_bytes(encoding=__import__('cryptography.hazmat.primitives.serialization', fromlist=['Encoding']).Encoding.PEM).decode(),
        'clientKeyPem': client_key.read_text(),
        'serverCertDer': str(server_der),
        'clientCertDer': str(client_der),
        'clientKey': str(client_key),
    }
    (root / 'cert-info.json').write_text(json.dumps(info, ensure_ascii=False, indent=1), encoding='utf-8')
    return info

async def main():
    ap = argparse.ArgumentParser()
    ap.add_argument('--root', required=True)
    ap.add_argument('--port', type=int, default=4841)
    ap.add_argument('--host', default='127.0.0.1')
    args = ap.parse_args()
    logging.basicConfig(level=logging.ERROR)
    root = Path(args.root)
    info = await ensure_certs(root)
    server = Server(user_manager=Users())
    await server.init()
    server.set_endpoint(f'opc.tcp://{args.host}:{args.port}')
    server.set_security_policy([ua.SecurityPolicyType.Basic256Sha256_SignAndEncrypt])
    await server.load_certificate(info['serverCertDer'])
    await server.load_private_key(str(root / 'server.key.pem'))
    idx = await server.register_namespace(info['namespace'])
    object_node = await server.nodes.objects.add_object(idx, 'Demo')
    value = await object_node.add_variable(ua.NodeId('Value', idx, ua.NodeIdType.String), ua.QualifiedName('Value', idx), 42.5)
    await value.set_writable()
    text = await object_node.add_variable(ua.NodeId('Text', idx, ua.NodeIdType.String), ua.QualifiedName('Text', idx), 'secure-sim')
    await text.set_writable()
    async with server:
        print('READY', flush=True)
        stop = asyncio.Event()
        loop = asyncio.get_running_loop()
        for sig in (signal.SIGINT, signal.SIGTERM):
            try: loop.add_signal_handler(sig, stop.set)
            except NotImplementedError: pass
        try:
            await stop.wait()
        except asyncio.CancelledError:
            pass

if __name__ == '__main__':
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        pass
