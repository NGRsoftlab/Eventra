import type { SessionHeaderKey } from "./session-header";

export type SessionFieldHint = {
  key: SessionHeaderKey;
  label: string;
  placeholder: string;
  hint: string;
};

export const SESSION_PROTO_HINT =
  "@proto: tcp, udp или icmp. Пусто — udp для dns, snmp, radius, dhcp, quic, tftp, sip, krb5 и ikev2, иначе tcp; icmp ходит только с @app: raw.";

export const SESSION_APP_HINT =
  "@app: raw, http, http2, smtp, imap, pop3, dns, tls, ssh, snmp, radius, dhcp, quic, mqtt, tftp, ftp, sip, ldap, krb5, smb2, rdp, dcerpc, nfs или ikev2. Пусто — диалект сценария, а без сценария — http.";

export const SESSION_FIELD_HINTS: SessionFieldHint[] = [
  {
    key: "client",
    label: "Клиент",
    placeholder: "{user_ip} или ip:порт",
    hint: "@client: IPv4 или IPv4:порт. Пусто — адрес из подсетей клиентов, порт случайный 49152…65535.",
  },
  {
    key: "server",
    label: "Сервер",
    placeholder: "ip:порт",
    hint: "@server: IPv4 или IPv4:порт. Пусто — сервер сценария, порт диалекта: 80 http, http2 и raw, 25 smtp, 143 imap, 110 pop3, 53 dns, 22 ssh, 21 ftp, 161 snmp, 162 трап snmp, 1812 radius, 67 dhcp, 69 tftp, 443 tls и quic, 1883 mqtt, 389 ldap, 88 krb5, 445 smb2, 3389 rdp, 135 dcerpc, 2049 nfs, 500 ikev2, 5060 sip.",
  },
  {
    key: "client-mac",
    label: "MAC клиента",
    placeholder: "02:00:+IP",
    hint: "@client-mac: MAC клиента. Пусто — 02:00: и четыре байта IP.",
  },
  {
    key: "server-mac",
    label: "MAC сервера",
    placeholder: "MAC шлюза",
    hint: "@server-mac: MAC сервера. Пусто — MAC шлюза сценария, по умолчанию 02:00:00:00:00:01.",
  },
  {
    key: "vlan",
    label: "VLAN",
    placeholder: "без тега",
    hint: "@vlan: тег 802.1Q, 0…4094. Пусто или 0 — кадры без тега.",
  },
  {
    key: "dscp",
    label: "DSCP",
    placeholder: "0",
    hint: "@dscp: класс обслуживания 0…63, пишется в ToS старшими шестью битами. Пусто — 0.",
  },
  {
    key: "ttl",
    label: "TTL",
    placeholder: "128/64",
    hint: "@ttl: 1…255 одним числом на обе стороны или клиент/сервер. Пусто — 128 у клиента, 64 у сервера.",
  },
  {
    key: "window",
    label: "Окно TCP",
    placeholder: "64240/65535",
    hint: "@window: окно TCP 1…65535 одним числом или клиент/сервер. Пусто — 64240 у клиента, 65535 у сервера.",
  },
  {
    key: "mss",
    label: "MSS",
    placeholder: "по MTU",
    hint: "@mss: 64…9176 и не больше MTU карты минус 40. Пусто — меньшее из 1460 и MTU минус 40.",
  },
];

export const SESSION_KEY_REFERENCE: Array<{ key: string; value: string; fallback: string }> = [
  { key: "@proto", value: "tcp, udp или icmp", fallback: "udp для dns, snmp, radius, dhcp, quic, tftp, sip, krb5 и ikev2, иначе tcp" },
  {
    key: "@app",
    value: "raw, http, http2, smtp, imap, pop3, dns, tls, ssh, snmp, radius, dhcp, quic, mqtt, tftp, ftp, sip, ldap, krb5, smb2, rdp, dcerpc, nfs, ikev2",
    fallback: "диалект сценария",
  },
  { key: "@client", value: "IPv4 или IPv4:порт", fallback: "подсети клиентов, порт 49152…65535" },
  { key: "@server", value: "IPv4 или IPv4:порт", fallback: "сервер и порт диалекта" },
  { key: "@client-mac", value: "MAC клиента", fallback: "02:00: и четыре байта IP" },
  { key: "@server-mac", value: "MAC сервера", fallback: "MAC шлюза, 02:00:00:00:00:01" },
  { key: "@vlan", value: "0…4094", fallback: "без тега" },
  { key: "@dscp", value: "0…63", fallback: "0" },
  { key: "@ttl", value: "1…255 или клиент/сервер", fallback: "128/64" },
  { key: "@window", value: "1…65535 или клиент/сервер", fallback: "64240/65535" },
  { key: "@mss", value: "64…9176, не больше MTU минус 40", fallback: "меньшее из 1460 и MTU минус 40" },
];

export const SESSION_DIALECT_KEYS: Array<{ dialect: string; keys: string }> = [
  {
    dialect: "smtp",
    keys: "@mail-from: sales@example.ru — отправитель, @rcpt-to: a@example.ru, b@example.ru — получатели",
  },
  {
    dialect: "dns",
    keys:
      "@dns.qname: имя в запросе (обязательно), @dns.qtype: A, AAAA, CNAME, MX, NS, PTR или TXT, " +
      "@dns.qclass: IN, CH или ANY, @dns.answer: ответ через запятую, " +
      "@dns.rcode: noerror, formerr, servfail, nxdomain или refused, " +
      "@dns.edns: on или off — OPT-запись, @dns.tc: on или off — усечённый ответ",
  },
  {
    dialect: "tls",
    keys:
      "@tls.sni: имя сервера, @tls.alpn: h2, http/1.1; @tls.bytes: 1024/8192 — объём данных приложения, " +
      "@tls.version: 1.0, 1.1, 1.2 или 1.3, @tls.ciphers: 0x1301, 0xc02f — шестнадцатеричные коды, " +
      "@tls.curves: x25519, secp256r1, secp384r1",
  },
  {
    dialect: "ssh",
    keys:
      "@ssh.software: OpenSSH_9.6p1 — баннер клиента, @ssh.server: баннер сервера, " +
      "@ssh.kex, @ssh.ciphers, @ssh.macs, @ssh.host-keys — списки алгоритмов через запятую",
  },
  {
    dialect: "snmp",
    keys:
      "@snmp.version: 1 или 2c, @snmp.community: public, @snmp.oid: 1.3.6.1.2.1.1.5.0, " +
      "@snmp.value: значение в ответе агента, @snmp.mode: get или trap, @snmp.trap-oid: OID трапа, @snmp.uptime: тики",
  },
  {
    dialect: "radius",
    keys:
      "@radius.user: имя пользователя, @radius.secret: общий секрет для подписи, " +
      "@radius.nas: адрес NAS, @radius.reply: accept или reject",
  },
  {
    dialect: "dhcp",
    keys:
      "@dhcp.mode: discover или request, @dhcp.hostname, @dhcp.vendor, " +
      "@dhcp.fingerprint: 1,3,6,15,119,252 — список запрашиваемых опций, " +
      "@dhcp.offered, @dhcp.router, @dhcp.dns — адреса из ответа, @dhcp.broadcast: on или off",
  },
  {
    dialect: "quic",
    keys: "@quic.sni: имя сервера (обязательно), @quic.alpn: h3, @quic.retry: on или off — проверка адреса, @quic.negotiate: on или off — согласование версии, @quic.early-data: on или off — 0-RTT",
  },
  {
    dialect: "mqtt",
    keys:
      "@mqtt.topic: sensors/host/telemetry, @mqtt.client-id: имя клиента, @mqtt.payload: сообщение, " +
      "@mqtt.keepalive: 60, @mqtt.version: 3 или 4, @mqtt.user и @mqtt.pass — логин и пароль",
  },
  {
    dialect: "tftp",
    keys: "@tftp.file: config.txt, @tftp.mode: octet или netascii, @tftp.blocks: 2, @tftp.data — данные блоков",
  },
  {
    dialect: "ftp",
    keys:
      "@ftp.user, @ftp.pass, @ftp.path: /pub/config.txt, @ftp.banner: 220 … — приветствие, " +
      "@ftp.data: on или off — отдельное соединение, @ftp.data-port: порт данных, @ftp.data-body — содержимое файла",
  },
  {
    dialect: "sip",
    keys:
      "@sip.user: 1001, @sip.callee: 1002, @sip.domain, @sip.user-agent, " +
      "@sip.media: on или off — поток RTP, @sip.media-port, @sip.packets: 20",
  },
  {
    dialect: "imap",
    keys: "@imap.user, @imap.pass, @imap.mailbox: INBOX, @imap.banner: * OK …",
  },
  {
    dialect: "pop3",
    keys: "@pop3.user, @pop3.pass, @pop3.messages: 2, @pop3.banner: +OK …",
  },
  {
    dialect: "http2",
    keys: "@http2.method: GET, @http2.path: /, @http2.authority: host, @http2.user-agent",
  },
  {
    dialect: "ldap",
    keys: "@ldap.dn: cn=admin,dc=example,dc=com, @ldap.pass, @ldap.version: 2 или 3",
  },
  {
    dialect: "krb5",
    keys: "@krb5.realm: EXAMPLE.COM, @krb5.principal: user1, @krb5.service: krbtgt/REALM",
  },
  {
    dialect: "smb2",
    keys: "@smb2.dialect: 2.0.2, 2.1, 3.0.2 или 3.1.1",
  },
  {
    dialect: "rdp",
    keys: "@rdp.cookie: mstshash=user, @rdp.protocols: 0…15 — маска протоколов",
  },
  {
    dialect: "dcerpc",
    keys: "@dcerpc.interface: UUID, @dcerpc.version: номер версии интерфейса",
  },
  {
    dialect: "nfs",
    keys: "@nfs.program: 100003, @nfs.version: 2…4",
  },
  {
    dialect: "ikev2",
    keys: "@ikev2.proposals: 1…8 — число предложений в SA",
  },
];

export const SESSION_REPLICAS: Array<{ marker: string; text: string }> = [
  { marker: ">>>", text: "реплика клиента, каждая строка уходит с CRLF" },
  { marker: "<<<", text: "реплика сервера, каждая строка уходит с CRLF" },
  { marker: ">>> lf", text: "то же с LF, без возврата каретки" },
  { marker: ">>> hex", text: "байты парами: 16 03 01 00 2a" },
];

export const SESSION_EXAMPLE = `@app: raw
@client: {user_ip}
@server: 198.51.100.110:110
@dscp: 46
@ttl: 128/64
@mss: 1380
>>>
USER {faker.username}
PASS {faker.password}
<<<
+OK
>>>
QUIT`;
