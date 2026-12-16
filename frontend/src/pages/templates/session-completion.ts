// Автодополнение синтаксиса сессий в редакторе трафика: ключи конверта
// (@proto, @app, @client...), ключи диалектов (@dns.qname, @tls.sni...) с
// подсказками по значениям и маркеры реплик (>>>, <<<).
//
// Правила отображения совпадают с разбором генератором
// (internal/protocol/wire_envelope.go): конверт идёт подряд с первой строки,
// ключ начинается с первого символа строки, конверт кончается на первой
// строке без @. Поэтому подсказки по @ключам предлагаем только внутри
// конверта: на строках до первой строки без @ включительно.

import type { Completion, CompletionContext, CompletionResult, CompletionSource } from "@codemirror/autocomplete";
import type { Text } from "@codemirror/state";

export const SESSION_DIALECT_NAMES = [
  "http",
  "raw",
  "smtp",
  "dns",
  "tls",
  "ssh",
  "snmp",
  "radius",
  "dhcp",
  "quic",
  "mqtt",
  "tftp",
  "ftp",
  "sip",
  "imap",
  "pop3",
  "http2",
  "ldap",
  "krb5",
  "smb2",
  "rdp",
  "dcerpc",
  "nfs",
  "ikev2",
];

const ON_OFF = ["on", "off"];

type SessionKeyHint = {
  key: string; // без "@": "dns.qname"
  value: string; // краткий синтаксис значения
  info?: string; // описание и значение по умолчанию
  options?: string[]; // допустимые значения для автодополнения после ":"
};

export const SESSION_ENVELOPE_KEYS: SessionKeyHint[] = [
  {
    key: "proto",
    value: "tcp | udp | icmp",
    options: ["tcp", "udp", "icmp"],
    info: "По умолчанию udp для dns, snmp, radius, dhcp, quic, tftp, sip, krb5 и ikev2, иначе tcp. icmp только с @app: raw.",
  },
  {
    key: "app",
    value: "диалект",
    options: SESSION_DIALECT_NAMES,
    info: "Диалект этой сессии, иначе — диалект сценария.",
  },
  {
    key: "client",
    value: "ip[:порт]",
    info: "IP клиента. Пусто — случайный адрес из подсетей клиентов, порт эфемерный.",
  },
  {
    key: "server",
    value: "ip[:порт]",
    info: "Сервер сессии. Пусто — сервер сценария, порт — стандартный для диалекта.",
  },
  { key: "client-mac", value: "MAC", info: "MAC клиента. Пусто — 02:00: и четыре байта IP клиента." },
  { key: "server-mac", value: "MAC", info: "MAC сервера. Пусто — MAC шлюза сценария." },
  { key: "vlan", value: "0…4094", info: "Тег 802.1Q. Пусто или 0 — кадры без тега." },
  { key: "dscp", value: "0…63", info: "Класс обслуживания IP. Пусто — 0." },
  { key: "ttl", value: "1…255 | клиент/сервер", info: "TTL пакетов. Пусто — 128 у клиента, 64 у сервера." },
  { key: "window", value: "1…65535 | клиент/сервер", info: "Окно TCP. Пусто — 64240/65535." },
  { key: "mss", value: "64…9176", info: "Размер TCP-сегмента, не больше MTU карты минус 40. Пусто — по MTU." },
  { key: "mail-from", value: "адрес", info: "Отправитель письма SMTP, важнее заголовка From." },
  { key: "rcpt-to", value: "адреса через запятую", info: "Получатели SMTP, важнее To/Cc/Bcc. Можно несколько строк." },
];

export const SESSION_DIALECT_KEY_HINTS: SessionKeyHint[] = [
  { key: "dns.qname", value: "имя", info: "Имя в запросе, обязательно. Метки до 63 символов, имя до 253." },
  {
    key: "dns.qtype",
    value: "A | AAAA | CNAME | MX | NS | PTR | TXT",
    options: ["A", "AAAA", "CNAME", "MX", "NS", "PTR", "TXT"],
    info: "Тип записи, по умолчанию A.",
  },
  { key: "dns.qclass", value: "IN | CH | ANY", options: ["IN", "CH", "ANY"], info: "Класс запроса, по умолчанию IN." },
  {
    key: "dns.answer",
    value: "значения через запятую",
    info: "Адреса для A/AAAA, имена для CNAME/NS/PTR, приоритет и имя для MX. TXT — одна строка.",
  },
  {
    key: "dns.rcode",
    value: "noerror | formerr | servfail | nxdomain | refused",
    options: ["noerror", "formerr", "servfail", "nxdomain", "refused"],
    info: "По умолчанию noerror с ответом, nxdomain без ответа.",
  },
  {
    key: "dns.edns",
    value: "on | off",
    options: ON_OFF,
    info: "on — OPT-запись с размером буфера 1232 в запросе и ответе.",
  },
  { key: "dns.tc", value: "on | off", options: ON_OFF, info: "on — бит усечения, ответ без записей." },
  { key: "tls.sni", value: "имя", info: "Имя сервера в ClientHello. Пусто — расширение SNI не отправляется." },
  { key: "tls.alpn", value: "через запятую", info: "Например h2, http/1.1." },
  {
    key: "tls.bytes",
    value: "число | клиент/сервер",
    info: "Объём данных приложения. По умолчанию 1024/8192, до 16 МиБ на сторону.",
  },
  {
    key: "tls.version",
    value: "1.0 | 1.1 | 1.2 | 1.3",
    options: ["1.3", "1.2", "1.1", "1.0"],
    info: "Версия протокола, по умолчанию 1.3.",
  },
  {
    key: "tls.ciphers",
    value: "0x… через запятую",
    info: "Шифры в порядке предложения, например 0x1301, 0xc02f. Задают отпечаток JA3.",
  },
  { key: "tls.curves", value: "x25519, secp256r1…", info: "Группы ключей или шестнадцатеричные коды." },
  { key: "ssh.software", value: "баннер", info: "Баннер клиента после SSH-2.0-, по умолчанию OpenSSH_9.6p1." },
  { key: "ssh.server", value: "баннер", info: "Баннер сервера, по умолчанию OpenSSH_9.2p1 Debian." },
  { key: "ssh.kex", value: "через запятую", info: "Алгоритмы обмена ключами, по умолчанию наборы OpenSSH 9.x." },
  { key: "ssh.host-keys", value: "через запятую", info: "Алгоритмы ключей хоста." },
  { key: "ssh.ciphers", value: "через запятую", info: "Шифры." },
  { key: "ssh.macs", value: "через запятую", info: "MAC-алгоритмы." },
  { key: "snmp.version", value: "1 | 2c", options: ["1", "2c"], info: "Версия SNMP, по умолчанию 2c." },
  { key: "snmp.community", value: "строка", info: "Строка сообщества, по умолчанию public." },
  { key: "snmp.oid", value: "OID", info: "OID в запросе и ответе, по умолчанию 1.3.6.1.2.1.1.1.0." },
  { key: "snmp.value", value: "текст", info: "Значение в ответе агента." },
  {
    key: "snmp.mode",
    value: "get | trap",
    options: ["get", "trap"],
    info: "trap — один пакет на порт 162 без ответа, требует @snmp.version: 2c.",
  },
  { key: "snmp.trap-oid", value: "OID", info: "OID трапа, по умолчанию 1.3.6.1.6.3.1.1.5.3 (linkDown)." },
  { key: "snmp.uptime", value: "тики", info: "Аптайм агента, по умолчанию 12456." },
  { key: "radius.user", value: "имя", info: "Имя пользователя, по умолчанию epsgen." },
  {
    key: "radius.secret",
    value: "секрет",
    info: "Общий секрет для подписи пакетов по RFC 2865, по умолчанию testing123.",
  },
  { key: "radius.nas", value: "IPv4", info: "Адрес NAS в атрибуте NAS-IP-Address. Пусто — адрес клиента." },
  {
    key: "radius.reply",
    value: "accept | reject",
    options: ["accept", "reject"],
    info: "Ответ сервера, по умолчанию accept.",
  },
  {
    key: "dhcp.mode",
    value: "discover | request",
    options: ["discover", "request"],
    info: "discover — четыре сообщения, request — продление аренды. По умолчанию discover.",
  },
  { key: "dhcp.hostname", value: "имя", info: "Опция 12, по умолчанию epsgen-pc." },
  { key: "dhcp.vendor", value: "строка", info: "Опция 60, по умолчанию MSFT 5.0." },
  { key: "dhcp.fingerprint", value: "список опций", info: "Опция 55, по умолчанию 1,3,6,15,119,252." },
  { key: "dhcp.offered", value: "IPv4", info: "Предложенный адрес, по умолчанию 192.168.1.24." },
  { key: "dhcp.router", value: "IPv4", info: "Маршрутизатор. Пусто — как у dhcp.dns." },
  { key: "dhcp.dns", value: "IPv4", info: "DNS-сервер, по умолчанию 192.168.1.1." },
  { key: "dhcp.broadcast", value: "on | off", options: ON_OFF, info: "По умолчанию on — кадры в 255.255.255.255." },
  { key: "quic.sni", value: "имя", info: "Имя сервера в ClientHello, обязательно." },
  { key: "quic.alpn", value: "через запятую", info: "По умолчанию h3." },
  {
    key: "quic.retry",
    value: "on | off",
    options: ON_OFF,
    info: "on — сервер отвечает Retry с токеном, клиент повторяет Initial.",
  },
  {
    key: "quic.negotiate",
    value: "on | off",
    options: ON_OFF,
    info: "on — Version Negotiation с неизвестной версией.",
  },
  {
    key: "quic.early-data",
    value: "on | off",
    options: ON_OFF,
    info: "on — пакет 0-RTT после Initial. Не сочетается с quic.retry.",
  },
  { key: "mqtt.topic", value: "топик", info: "Топик подписки и публикации, по умолчанию sensors/host/telemetry." },
  { key: "mqtt.payload", value: "сообщение", info: "Публикуемое сообщение. Непустое тело шага важнее." },
  { key: "mqtt.client-id", value: "идентификатор", info: "Пусто — epsgen-xxxxxxxx." },
  { key: "mqtt.keepalive", value: "секунды", info: "Период пинга, по умолчанию 60." },
  { key: "mqtt.version", value: "3 | 4", options: ["4", "3"], info: "4 — MQTT 3.1.1 (по умолчанию), 3 — 3.1." },
  { key: "mqtt.user", value: "логин", info: "Включает флаг логина в CONNECT." },
  { key: "mqtt.pass", value: "пароль", info: "Флаг пароля. Без mqtt.user — ошибка события." },
  { key: "tftp.file", value: "имя", info: "Имя файла. Пусто — config.txt." },
  {
    key: "tftp.mode",
    value: "octet | netascii",
    options: ["octet", "netascii"],
    info: "Режим передачи, по умолчанию octet.",
  },
  { key: "tftp.data", value: "содержимое", info: "Содержимое файла. Непустое тело шага важнее." },
  { key: "tftp.blocks", value: "1…64", info: "Без тела — столько блоков по 512 байт, по умолчанию 2." },
  { key: "ftp.user", value: "логин", info: "По умолчанию anonymous." },
  { key: "ftp.pass", value: "пароль", info: "По умолчанию epsgen@example.ru." },
  { key: "ftp.path", value: "путь", info: "Файл для RETR, по умолчанию /pub/config.txt." },
  { key: "ftp.banner", value: "строка", info: "Приветствие сервера, по умолчанию 220 (vsFTPd 3.0.5)." },
  { key: "ftp.data", value: "on | off", options: ON_OFF, info: "Второе соединение с файлом, по умолчанию on." },
  { key: "ftp.data-port", value: "порт", info: "Порт данных. Пусто — 40000 плюс порт клиента mod 2000." },
  { key: "ftp.data-body", value: "содержимое", info: "Содержимое файла. Непустое тело шага важнее." },
  { key: "sip.user", value: "номер", info: "Вызывающий номер, по умолчанию 1001." },
  { key: "sip.callee", value: "номер", info: "Вызываемый номер, по умолчанию 1002." },
  { key: "sip.domain", value: "домен", info: "Пусто — IP сервера." },
  { key: "sip.user-agent", value: "клиент", info: "По умолчанию Zoiper 5.6." },
  { key: "sip.media", value: "on | off", options: ON_OFF, info: "Поток RTP, по умолчанию on." },
  { key: "sip.media-port", value: "порт", info: "Порт RTP. Пусто — порт сигнализации плюс два." },
  { key: "sip.packets", value: "1…400", info: "Пакетов RTP в каждую сторону, по умолчанию 20." },
  { key: "imap.user", value: "логин", info: "По умолчанию ivanov." },
  { key: "imap.pass", value: "пароль", info: "По умолчанию secret." },
  { key: "imap.mailbox", value: "папка", info: "По умолчанию INBOX." },
  { key: "imap.banner", value: "строка", info: "Приветствие сервера." },
  { key: "pop3.user", value: "логин", info: "По умолчанию ivanov." },
  { key: "pop3.pass", value: "пароль", info: "По умолчанию secret." },
  { key: "pop3.messages", value: "1…100", info: "Писем в ящике, по умолчанию 2." },
  { key: "pop3.banner", value: "строка", info: "Приветствие сервера." },
  { key: "http2.method", value: "метод", info: "По умолчанию GET." },
  { key: "http2.path", value: "путь", info: "По умолчанию /." },
  { key: "http2.authority", value: "host[:порт]", info: "Пусто — адрес сервера." },
  { key: "http2.user-agent", value: "строка", info: "По умолчанию epsgen/1.0." },
  { key: "ldap.dn", value: "DN", info: "По умолчанию cn=admin,dc=example,dc=com." },
  { key: "ldap.pass", value: "пароль", info: "По умолчанию secret." },
  { key: "ldap.version", value: "2 | 3", options: ["3", "2"], info: "Версия протокола, по умолчанию 3." },
  { key: "krb5.realm", value: "REALM", info: "По умолчанию EXAMPLE.COM." },
  { key: "krb5.principal", value: "имя", info: "По умолчанию user1." },
  { key: "krb5.service", value: "сервис", info: "По умолчанию krbtgt/REALM." },
  {
    key: "smb2.dialect",
    value: "2.0.2 | 2.1 | 3.0.2 | 3.1.1",
    options: ["3.1.1", "3.0.2", "2.1", "2.0.2"],
    info: "Выбранный диалект, по умолчанию 3.1.1.",
  },
  { key: "rdp.cookie", value: "строка", info: "Например mstshash=user." },
  { key: "rdp.protocols", value: "0…15", info: "Маска согласуемых протоколов, по умолчанию 11." },
  { key: "dcerpc.interface", value: "UUID", info: "UUID интерфейса, по умолчанию epmapper." },
  { key: "dcerpc.version", value: "1…65535", info: "Версия интерфейса, по умолчанию 3." },
  { key: "nfs.program", value: "номер", info: "Программа ONC RPC, по умолчанию 100003 (NFS)." },
  { key: "nfs.version", value: "2…4", info: "Версия программы, по умолчанию 3." },
  { key: "ikev2.proposals", value: "1…8", info: "Сколько предложений положить в SA, по умолчанию 1." },
];

const ALL_KEY_HINTS = [...SESSION_ENVELOPE_KEYS, ...SESSION_DIALECT_KEY_HINTS];

const REPLICA_OPTIONS: Array<{ marker: string; detail: string }> = [
  { marker: ">>>", detail: "реплика клиента, строки уходят с CRLF" },
  { marker: "<<<", detail: "реплика сервера, строки уходят с CRLF" },
  { marker: ">>> lf", detail: "реплика клиента с LF" },
  { marker: ">>> hex", detail: "байты клиента: 16 03 01 00 2a" },
  { marker: "<<< hex", detail: "байты сервера в hex" },
];

// Номер строки (1-based), на которой кончается конверт: первая строка,
// не начинающаяся с @.
function envelopeEndLine(doc: Text): number {
  for (let number = 1; number <= doc.lines; number += 1) {
    if (!doc.line(number).text.startsWith("@")) return number;
  }
  return doc.lines;
}

function insideEnvelope(context: CompletionContext): boolean {
  return context.state.doc.lineAt(context.pos).number <= envelopeEndLine(context.state.doc);
}

// @ключ: подсказка по имени ключа в начале строки конверта.
function keyCompletions(context: CompletionContext): CompletionResult | null {
  if (!insideEnvelope(context)) return null;
  const line = context.state.doc.lineAt(context.pos);
  const before = context.state.sliceDoc(line.from, context.pos);
  const match = /^@([A-Za-z0-9.-]*)$/.exec(before);
  if (!match) return null;
  const typed = match[1].toLowerCase();
  const options: Completion[] = ALL_KEY_HINTS.filter(
    (hint) => !typed || hint.key.startsWith(typed) || hint.key.split(".").pop()!.startsWith(typed)
  ).map((hint) => ({
    label: `@${hint.key}`,
    detail: hint.value,
    info: hint.info || "",
    type: "keyword",
    apply: `@${hint.key}: `,
  }));
  if (!options.length) return null;
  return { from: line.from, to: context.pos, options, validFor: /^@[A-Za-z0-9.-]*$/ };
}

// @ключ: значение: подсказка по значению, если для ключа есть список.
// Дополняет последний элемент списка через запятую.
function valueCompletions(context: CompletionContext): CompletionResult | null {
  if (!insideEnvelope(context)) return null;
  const line = context.state.doc.lineAt(context.pos);
  const before = context.state.sliceDoc(line.from, context.pos);
  const match = /^@([A-Za-z][A-Za-z0-9.-]*):\s*([A-Za-z0-9.,/x+-]*)$/.exec(before);
  if (!match) return null;
  const hint = ALL_KEY_HINTS.find((item) => item.key === match[1].toLowerCase());
  if (!hint?.options?.length) return null;
  const typed = match[2];
  const comma = typed.lastIndexOf(",");
  const token = comma < 0 ? typed : typed.slice(comma + 1);
  const from = context.pos - token.length;
  const options: Completion[] = hint.options.map((value) => ({ label: value, type: "constant" }));
  return { from, to: context.pos, options, validFor: /^[A-Za-z0-9.,/x+-]*$/ };
}

// Маркеры реплик в начале строки после > или <.
function replicaCompletions(context: CompletionContext): CompletionResult | null {
  const line = context.state.doc.lineAt(context.pos);
  const before = context.state.sliceDoc(line.from, context.pos);
  if (!/^[<>]{1,2}$/.test(before)) return null;
  const options: Completion[] = REPLICA_OPTIONS.map((item) => ({
    label: item.marker,
    detail: item.detail,
    type: "keyword",
    apply: `${item.marker}\n`,
  }));
  return { from: line.from, to: context.pos, options, validFor: /^[<>]*$/ };
}

export const sessionCompletionSource: CompletionSource = (context) =>
  keyCompletions(context) ?? valueCompletions(context) ?? replicaCompletions(context);

// Объединяет несколько источников: срабатывает первый, что вернул результат.
export function combineCompletionSources(...sources: CompletionSource[]): CompletionSource {
  return (context) => {
    for (const source of sources) {
      const result = source(context);
      if (result) return result;
    }
    return null;
  };
}
