package mcp

import "encoding/json"

const configSchema = `{
  "type": "object",
  "description": "Конфигурация нагрузки: та же структура, что поле config в ответе get_load_job. Надёжнее всего взять за образец существующую задачу.",
  "properties": {
    "duration": {"type": "string", "description": "Длительность прогона в формате Go: 30s, 10m, 1h. Пусто - пока не остановят."},
    "max_events": {"type": "integer", "minimum": 0, "maximum": 1000000000000, "description": "Сколько событий сгенерировать за прогон, считая ошибки и отброшенные. 0 - без лимита. Вместе с duration прогон кончается по тому, что наступит раньше."},
    "repeat": {"type": "boolean", "description": "Повторять прогон после окончания duration."},
    "sources": {
      "type": "array",
      "minItems": 1,
      "description": "Источники событий, у каждого свой получатель и темп.",
      "items": {
        "type": "object",
        "properties": {
          "name": {"type": "string"},
          "type": {"type": "string", "enum": ["syslog", "raw", "netflow", "http", "kafka", "jdbc", "snmptrap", "beats", "wire", "wireload"], "description": "Протокол отправки. wire - синтетические TCP-сессии кадрами в сетевую карту генератора (сенсоры трафика). wireload - непрерывный поток кадров в карту без сессий и шаблонов, темп задаётся в кадрах в секунду (нагрузочное тестирование сенсора)."},
          "receiver": {
            "type": "object",
            "properties": {
              "host": {"type": "string", "description": "Адрес получателя (SIEM, коллектор). Для wire - IPv4 сервера сессии, которого в сети нет."},
              "port": {"type": "integer"},
              "transport": {"type": "string", "description": "syslog/raw: tcp, udp или tls; netflow и snmptrap: udp; beats: tcp; wire: tcp, udp или icmp; http: http или https."}
            },
            "required": ["host"]
          },
          "wire": {
            "type": "object",
            "description": "Только для type=wire: генератор сам строит обе стороны сессии (TCP или UDP) и пишет кадры в карту. Одно событие - одна сессия. Строки @client: ip[:port] и @server: ip[:port] в начале события задают адреса этой сессии.",
            "properties": {
              "interface": {"type": "string", "description": "Карта генератора из wire_interfaces в list_generators: их разрешает администратор у хоста."},
              "dialect": {"type": "string", "enum": ["http", "raw", "smtp", "dns", "tls", "ssh", "snmp", "radius", "dhcp", "quic", "mqtt", "tftp", "ftp", "sip", "imap", "pop3", "http2", "ldap", "krb5", "smb2", "rdp", "dcerpc", "nfs", "ikev2"], "description": "Как событие превращается в сессию по умолчанию: http - событие это HTTP-запрос, иначе оно уходит телом POST /upload; raw - реплики >>>/<<< или всё событие одной репликой клиента как есть; smtp - событие это письмо, диалог SMTP строится сам; dns - запрос и ответ из строк @dns.qname/@dns.qtype/@dns.answer/@dns.rcode по UDP, @dns.qclass/@dns.edns/@dns.tc меняют класс, OPT-запись и бит усечения; tls - ClientHello с @tls.sni и @tls.alpn и зашифрованные записи объёмом @tls.bytes, @tls.version/@tls.ciphers/@tls.curves меняют отпечаток; ssh - баннеры и KEXINIT из @ssh.software, @ssh.server и списков @ssh.kex/@ssh.ciphers/@ssh.macs/@ssh.host-keys; snmp - GetRequest и GetResponse по UDP из @snmp.version/@snmp.community/@snmp.oid/@snmp.value; radius - Access-Request и Access-Accept из @radius.user/@radius.secret/@radius.nas/@radius.reply; dhcp - Discover/Offer/Request/Ack в широковещательный адрес из @dhcp.*; quic - Initial с TLS 1.3 и SNI из @quic.sni по UDP, @quic.retry, @quic.negotiate и @quic.early-data добавляют проверку адреса, согласование версии и 0-RTT; mqtt - CONNECT/SUBSCRIBE/PUBLISH из @mqtt.*; tftp - RRQ и блоки DATA/ACK из @tftp.*; ftp - диалог управления и отдельное соединение данных из @ftp.*; sip - INVITE и поток RTP из @sip.*; imap и pop3 - почтовые сессии из @imap.* и @pop3.*; http2 - h2c с HPACK из @http2.*; ldap - bind и unbind из @ldap.*; krb5 - AS-REQ и AS-REP из @krb5.*; smb2 - NEGOTIATE из @smb2.dialect; rdp - X.224 Connection Request из @rdp.*; dcerpc - bind к endpoint mapper из @dcerpc.*; nfs - NULL вызов ONC RPC из @nfs.*; ikev2 - IKE_SA_INIT из @ikev2.*. Строка @app: в начале события перекрывает."},
              "client_subnets": {"type": "array", "items": {"type": "string"}, "description": "IPv4-подсети клиентов, по умолчанию 10.0.0.0/8."},
              "gateway_mac": {"type": "string"},
              "vlan": {"type": "integer", "description": "Тег 802.1Q, 0 - без тега."},
              "mss": {"type": "integer", "description": "0 - по MTU карты."}
            },
            "required": ["interface"]
          },
          "wire_load": {
            "type": "object",
            "description": "Только для type=wireload: поток кадров в интерфейс генератора заданного профиля. Один кадр - одно событие, поэтому generation.eps здесь означает кадры в секунду. Шаблон и получатель не нужны.",
            "properties": {
              "interface": {"type": "string", "description": "Карта генератора из wire_interfaces в list_generators: их разрешает администратор у хоста."},
              "profile": {"type": "string", "enum": ["imix", "fixed", "syn", "icmp"], "description": "imix - смесь 60/25/15 процентов кадров 64/570/1514 байт; fixed - UDP одного размера; syn - TCP SYN; icmp - echo request."},
              "frame_size": {"type": "integer", "description": "Размер кадра Ethernet без FCS для fixed/syn/icmp, 60..1514 (с vlan до 1518), по умолчанию 1514."},
              "flows": {"type": "integer", "description": "Сколько разных 5-туплов крутить, 1..4096, по умолчанию 512."},
              "src_ip": {"type": "string", "description": "IPv4 источника, по умолчанию 10.0.0.1; адреса растут по числу потоков."},
              "dst_ip": {"type": "string", "description": "IPv4 назначения, по умолчанию 198.51.100.1."},
              "dst_mac": {"type": "string", "description": "MAC назначения, по умолчанию широковещательный."},
              "vlan": {"type": "integer", "description": "Тег 802.1Q, 0 - без тега."}
            },
            "required": ["interface"]
          },
          "sender": {
            "type": "object",
            "properties": {
              "src_ip": {"type": "string"},
              "hostname": {"type": "string"},
              "source_port": {"type": "integer"}
            }
          },
          "generation": {
            "type": "object",
            "properties": {
              "eps": {"type": "number", "description": "Событий в секунду от этого источника."},
              "template": {
                "type": "object",
                "description": "Ровно одно из полей: name - точный шаблон, group - случайный шаблон из группы, body - тело прямо в задаче.",
                "properties": {
                  "name": {"type": "string"},
                  "group": {"type": "string"},
                  "body": {"type": "string"}
                }
              },
              "field_overrides": {"type": "object", "description": "Переопределения плейсхолдеров: имя -> значение."}
            }
          }
        },
        "required": ["type", "receiver"],
        "additionalProperties": true
      }
    }
  },
  "required": ["sources"],
  "additionalProperties": true
}`

const executorSelectionProperties = `
    "executor_mode": {"type": "string", "enum": ["single", "all", "external", "set"], "description": "Раскладка по генераторам: single - один генератор executor_host_id, all - все, external - все кроме встроенного, set - набор executor_host_ids."},
    "executor_host_id": {"type": "integer", "minimum": 0, "description": "Генератор для режима single, 0 - встроенный. Список - list_generators."},
    "executor_host_ids": {"type": "array", "items": {"type": "integer", "minimum": 0}, "description": "Генераторы для режима set."}`

const templateProperties = `
    "name": {"type": "string", "description": "Уникальное имя шаблона: по нему задача выбирает точный шаблон."},
    "group": {"type": "string", "description": "Группа: задача с этой группой выбирает случайный шаблон из всех шаблонов группы."},
    "kind": {"type": "string", "enum": ["event", "traffic"], "description": "Вид: event (по умолчанию) - событие для SIEM; traffic - сессия для сенсоров трафика: строки @proto/@app/@client/@server/@vlan/... в начале и реплики >>>/<<<. При изменении пусто - вид не меняется."},
    "description": {"type": "string", "maxLength": 500, "description": "Пояснение для людей, при генерации не читается."},
    "body": {"type": "string", "description": "Тело события с плейсхолдерами в фигурных скобках, например {src_ip}. Список плейсхолдеров - list_placeholders."}`

const placeholderProperties = `
    "name": {"type": "string", "pattern": "^[A-Za-z0-9_.+-]+$", "description": "Имя без фигурных скобок: в шаблоне плейсхолдер пишется как {name}."},
    "category": {"type": "string", "description": "Категория в справочнике, по умолчанию Custom."},
    "description": {"type": "string", "description": "Что подставляется."},
    "rule": {
      "description": "Правило генерации. Строка - постоянное значение. Массив строк - случайный выбор одного значения. Объект {\"type\":\"choice\",\"values\":[...]} - то же, что массив. Объект {\"type\":\"template\",\"value\":\"...\"} - строка с функциями в фигурных скобках: {rand.int:MIN:MAX}, {rand.num:N}, {rand.hex:N}, {rand.alnum:N}, {rand.alpha:N}, {rand.upper_alnum:N}, {rand.lower_alnum:N}, {uuid}, {uuid_nodash}, {timestamp}, {timestamp_ms}, {unix_s}, {unix_ms} (к времени можно добавить смещение в часах: {timestamp:-3}), {ref:имя_плейсхолдера}. Строки внутри массива понимают те же функции.",
      "anyOf": [
        {"type": "string"},
        {"type": "array", "items": {"type": "string"}, "minItems": 1},
        {
          "type": "object",
          "properties": {
            "type": {"type": "string", "enum": ["choice", "template"]},
            "value": {"type": "string"},
            "values": {"type": "array", "items": {"type": "string"}}
          },
          "required": ["type"]
        }
      ]
    }`

var (
	emptySchema = json.RawMessage(`{"type": "object", "properties": {}, "additionalProperties": false}`)

	idSchema = json.RawMessage(`{
  "type": "object",
  "properties": {"id": {"type": "integer", "minimum": 1, "description": "Идентификатор задачи нагрузки."}},
  "required": ["id"],
  "additionalProperties": false
}`)

	listTemplatesSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "kind": {"type": "string", "enum": ["event", "traffic"], "description": "Только шаблоны этого вида: event - события для SIEM, traffic - сессии для сенсоров трафика. Пусто - все."},
    "group": {"type": "string", "description": "Только шаблоны этой группы."},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "default": 50},
    "offset": {"type": "integer", "minimum": 0, "default": 0}
  },
  "additionalProperties": false
}`)

	getTemplateSchema = json.RawMessage(`{
  "type": "object",
  "properties": {"id": {"type": "integer", "minimum": 1, "description": "Идентификатор шаблона."}},
  "required": ["id"],
  "additionalProperties": false
}`)

	renderTemplateSchema = json.RawMessage(`{
  "type": "object",
  "description": "Укажите template_id или body.",
  "properties": {
    "template_id": {"type": "integer", "minimum": 1, "description": "Сохранённый шаблон."},
    "body": {"type": "string", "description": "Тело шаблона с плейсхолдерами в фигурных скобках, например {src_ip}."},
    "json": {"type": "boolean", "default": false, "description": "Экранировать подстановки для JSON-шаблона."}
  },
  "additionalProperties": false
}`)

	createTemplateSchema = json.RawMessage(`{
  "type": "object",
  "properties": {` + templateProperties + `
  },
  "required": ["name", "group", "body"],
  "additionalProperties": false
}`)

	updateTemplateSchema = json.RawMessage(`{
  "type": "object",
  "description": "Шаблон сохраняется целиком: прочитайте его через get_template и передайте изменённую копию.",
  "properties": {
    "id": {"type": "integer", "minimum": 1, "description": "Идентификатор шаблона."},` + templateProperties + `
  },
  "required": ["id", "name", "group", "body"],
  "additionalProperties": false
}`)

	listPlaceholdersSchema = json.RawMessage(`{
  "type": "object",
  "properties": {"category": {"type": "string", "description": "Только плейсхолдеры этой категории."}},
  "additionalProperties": false
}`)

	previewPlaceholderSchema = json.RawMessage(`{
  "type": "object",
  "properties": {` + placeholderProperties + `
  },
  "required": ["name", "rule"],
  "additionalProperties": false
}`)

	createPlaceholderSchema = json.RawMessage(`{
  "type": "object",
  "properties": {` + placeholderProperties + `
  },
  "required": ["name", "rule"],
  "additionalProperties": false
}`)

	updatePlaceholderSchema = json.RawMessage(`{
  "type": "object",
  "description": "Плейсхолдер сохраняется целиком: возьмите id, rule и остальные поля из list_placeholders и передайте изменённую копию.",
  "properties": {
    "id": {"type": "integer", "minimum": 1, "description": "Идентификатор пользовательского плейсхолдера из list_placeholders."},` + placeholderProperties + `
  },
  "required": ["id", "name", "rule"],
  "additionalProperties": false
}`)

	createLoadJobSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "name": {"type": "string", "description": "Имя задачи."},
    "config": ` + configSchema + `,` + executorSelectionProperties + `
  },
  "required": ["name", "config"],
  "additionalProperties": false
}`)

	updateLoadJobSchema = json.RawMessage(`{
  "type": "object",
  "description": "Задача сохраняется целиком: прочитайте её через get_load_job и передайте изменённую копию.",
  "properties": {
    "id": {"type": "integer", "minimum": 1},
    "name": {"type": "string"},
    "config": ` + configSchema + `,` + executorSelectionProperties + `,
    "stop_running": {"type": "boolean", "default": false, "description": "Остановить запущенную задачу перед сохранением. Без него запущенная задача не сохраняется."}
  },
  "required": ["id", "name", "config"],
  "additionalProperties": false
}`)

	listRunsSchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "id": {"type": "integer", "minimum": 1, "description": "Идентификатор задачи нагрузки."},
    "limit": {"type": "integer", "minimum": 1, "maximum": 200, "default": 50}
  },
  "required": ["id"],
  "additionalProperties": false
}`)

	previewEventsSchema = json.RawMessage(`{
  "type": "object",
  "description": "Укажите job_id или config.",
  "properties": {
    "job_id": {"type": "integer", "minimum": 1, "description": "Сохранённая задача нагрузки."},
    "config": ` + configSchema + `,
    "count": {"type": "integer", "minimum": 1, "maximum": 10, "default": 3, "description": "Сколько событий собрать. Источник с шаблоном даёт по одному варианту на каждый свой шаблон, count на него не влияет."}
  },
  "additionalProperties": false
}`)

	sendEventsSchema = json.RawMessage(`{
  "type": "object",
  "description": "Укажите job_id или config.",
  "properties": {
    "job_id": {"type": "integer", "minimum": 1, "description": "Сохранённая задача нагрузки: берутся её источники и генератор."},
    "config": ` + configSchema + `,
    "source_index": {"type": "integer", "minimum": 0, "default": 0, "description": "Номер источника в sources, с нуля."},
    "count": {"type": "integer", "minimum": 1, "maximum": 20, "default": 1},
    "executor_host_id": {"type": "integer", "minimum": 0, "description": "Генератор, с которого уйдут события, 0 - встроенный. По умолчанию генератор задачи или встроенный."}
  },
  "additionalProperties": false
}`)
)
