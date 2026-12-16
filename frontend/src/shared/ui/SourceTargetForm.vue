<script setup lang="ts">
import { computed, ref, watch } from "vue";
import { CircleHelp } from "lucide-vue-next";
import AppPasswordInput from "./AppPasswordInput.vue";
import AppSelect from "./AppSelect.vue";
import AppTooltip from "./AppTooltip.vue";
import CodeEditor from "./CodeEditor.vue";
import {
  sourceTLSEnabled,
  type GeneratorSourceForm,
  type GeneratorSourceTab,
} from "../../app/state/lib/generator-config";
import {
  defaultJDBCPort,
  defaultReceiverPortForProtocol,
  isDefaultReceiverPort,
  jdbcDriverSupportsCACertificate,
  jdbcDriverSupportsClientCertificate,
  normalizeJDBCDriver,
  protocolSupportsSourceIPSpoof,
  protocolSupportsTLS,
  protocolSupportsTLSToggle,
  protocolTLSFollowsTransport,
  protocolTLSIsAlwaysOn,
  transportIsStream,
} from "../../app/state/lib/protocol";

const props = defineProps<{
  source: GeneratorSourceForm;
  protocols?: string[];
}>();

const source = props.source;
const sendTab = ref<GeneratorSourceTab>("conn");
const protocol = computed(() => source.protocol.toLowerCase());

const allProtocolOptions = [
  { value: "syslog", label: "syslog" },
  { value: "raw", label: "raw" },
  { value: "beats", label: "beats" },
  { value: "netflow", label: "netflow" },
  { value: "jdbc", label: "jdbc" },
  { value: "http", label: "http" },
  { value: "kafka", label: "kafka" },
  { value: "snmptrap", label: "snmptrap" },
];
const protocolOptions = computed(() =>
  props.protocols ? allProtocolOptions.filter((option) => props.protocols!.includes(option.value)) : allProtocolOptions
);
const syslogFramingOptions = [
  { value: "lf", label: "lf (перевод строки)" },
  { value: "octet", label: "octet-counting (RFC 6587)" },
];
const rawEncodingOptions = [
  { value: "text", label: "text" },
  { value: "hex", label: "hex" },
  { value: "base64", label: "base64" },
];
const beatsCodecOptions = [
  { value: "json", label: "json (объект как событие)" },
  { value: "plain", label: "plain (строкой в message)" },
];
const rawCodecOptions = [
  { value: "none", label: "как есть" },
  { value: "json_lines", label: "json_lines (событие в одну строку)" },
];
const udpOversizeOptions = [
  { value: "truncate", label: "обрезать" },
  { value: "error", label: "ошибка" },
  { value: "allow", label: "отправить как есть" },
];
const httpSchemeOptions = [
  { value: "https", label: "https" },
  { value: "http", label: "http" },
];
const httpMethodOptions = ["POST", "PUT", "DELETE", "GET"].map((value) => ({ value, label: value }));
const snmpVersionOptions = [
  { value: "v2c", label: "v2c" },
  { value: "v1", label: "v1" },
];
const netflowVersionOptions = [
  { value: 5, label: "v5" },
  { value: 9, label: "v9" },
  { value: 10, label: "v10 (IPFIX)" },
];
const jdbcDriverOptions = ["postgres", "oracle", "mssql", "mysql", "clickhouse"].map((value) => ({
  value,
  label: value,
}));
const kafkaAuthOptions = [
  { value: "none", label: "без SASL" },
  { value: "plain", label: "SASL/PLAIN" },
  { value: "scram-sha-256", label: "SASL/SCRAM-SHA-256" },
  { value: "scram-sha-512", label: "SASL/SCRAM-SHA-512" },
];
const kafkaCompressionOptions = ["none", "gzip", "snappy", "lz4", "zstd"].map((value) => ({ value, label: value }));
const kafkaAcksOptions = ["all", "leader", "none"].map((value) => ({ value, label: value }));

const transportOptions = computed(() => {
  if (protocol.value === "beats") return [{ value: "tcp", label: "tcp" }];
  if (protocol.value === "snmptrap" || protocol.value === "netflow") return [{ value: "udp", label: "udp" }];
  const options = [
    { value: "udp", label: "udp" },
    { value: "tcp", label: "tcp" },
  ];
  if (protocolSupportsTLS(protocol.value)) options.push({ value: "tls", label: "tls" });
  return options;
});
const isNetworkProtocol = computed(() => ["syslog", "raw", "beats", "snmptrap"].includes(protocol.value));
const showsTransport = computed(() => isNetworkProtocol.value);
const showsFraming = computed(() => protocol.value === "syslog" && transportIsStream(source.transport));
const showsSourceIP = computed(() => protocolSupportsSourceIPSpoof(protocol.value, source.transport));
const supportsUDPLimit = computed(
  () => (protocol.value === "syslog" || protocol.value === "raw") && source.transport === "udp"
);

const usesTLS = computed(() => sourceTLSEnabled(source));
const showsTLSToggle = computed(() => protocolSupportsTLSToggle(protocol.value));
const tlsToggleLocked = computed(() => {
  if (protocolTLSIsAlwaysOn(protocol.value)) return true;
  return (
    protocolTLSFollowsTransport(protocol.value) && protocol.value !== "http" && !transportIsStream(source.transport)
  );
});
const kafkaSASLEnabled = computed(() => {
  const mode = String(source.kafka_auth_mode || "none").toLowerCase();
  return mode !== "" && mode !== "none";
});
const kafkaSecurityProtocol = computed(() => {
  if (kafkaSASLEnabled.value) return usesTLS.value ? "SASL_SSL" : "SASL_PLAINTEXT";
  return usesTLS.value ? "SSL" : "PLAINTEXT";
});
const kafkaAuthHint = computed(
  () =>
    `PLAIN и SCRAM - это механизмы SASL, а не security.protocol. Протокол собирается из механизма и тогла TLS: сейчас ${kafkaSecurityProtocol.value}.`
);
const tlsToggleHint = computed(() => {
  if (protocolTLSIsAlwaysOn(protocol.value)) return "beats всегда работает поверх TLS.";
  if (protocol.value === "http") return "Включает схему https и вкладку с сертификатами.";
  if (protocolTLSFollowsTransport(protocol.value))
    return "Переводит отправку на транспорт tls. Поверх udp TLS недоступен.";
  if (protocol.value === "kafka")
    return `Шифрует соединение с брокером. Вместе с механизмом SASL даёт security.protocol = ${kafkaSecurityProtocol.value}.`;
  return "Шифрует соединение. Сертификат прикладывать не обязательно.";
});
// У HTTP «не проверять сертификат» живёт в своём блоке конфига, у остальных - в
// TLS. Тумблер один, а пишет туда, откуда его реально прочитает отправитель.
const insecureSkipVerify = computed({
  get: () => (protocol.value === "http" ? source.http_insecure_skip_verify : source.tls_insecure_skip_verify),
  set: (value: boolean) => {
    if (protocol.value === "http") source.http_insecure_skip_verify = value;
    else source.tls_insecure_skip_verify = value;
  },
});
const tlsAllowsCA = computed(() => protocol.value !== "jdbc" || jdbcDriverSupportsCACertificate(source.jdbc_driver));
const tlsAllowsClientCert = computed(
  () => protocol.value !== "jdbc" || jdbcDriverSupportsClientCertificate(source.jdbc_driver)
);

const sendTabs = computed(() => {
  const tabs: { value: GeneratorSourceTab; label: string }[] = [{ value: "conn", label: "Подключение" }];
  if (protocol.value === "http") tabs.push({ value: "http", label: "Headers / Query" });
  if (protocol.value === "beats") tabs.push({ value: "meta", label: "Метаданные" });
  if (usesTLS.value) tabs.push({ value: "tls", label: "TLS" });
  return tabs;
});
const activeSendTab = computed(() =>
  sendTabs.value.some((tab) => tab.value === sendTab.value) ? sendTab.value : "conn"
);

function applyProtocolDefaults() {
  const name = protocol.value;
  if (name === "http") {
    if (!source.http_scheme) source.http_scheme = "https";
    source.transport = source.http_scheme;
    const port = Number(source.receiver_port) || 0;
    if (isDefaultReceiverPort(port) || port === 80) source.receiver_port = source.http_scheme === "https" ? 443 : 80;
    if (!source.http_path) source.http_path = "/";
    if (!source.http_method) source.http_method = "POST";
    source.src_ip = "";
    return;
  }
  if (name === "kafka") {
    source.transport = "kafka";
    if (!source.kafka_client_id) source.kafka_client_id = "epsgen";
    source.src_ip = "";
    return;
  }
  if (name === "jdbc") {
    source.transport = "jdbc";
    source.jdbc_driver = normalizeJDBCDriver(source.jdbc_driver || "postgres");
    if (isDefaultReceiverPort(source.jdbc_port) || Number(source.jdbc_port) === 80) {
      source.jdbc_port = defaultJDBCPort(source.jdbc_driver);
    }
    source.src_ip = "";
    return;
  }
  if (name === "netflow") {
    source.transport = "udp";
    if (isDefaultReceiverPort(source.receiver_port)) source.receiver_port = defaultReceiverPortForProtocol(name);
    if (!source.netflow_version) source.netflow_version = 5;
    if (!source.netflow_template_interval) source.netflow_template_interval = 20;
    normalizeSourceIP();
    return;
  }
  if (name === "beats") {
    source.transport = "tcp";
    if (isDefaultReceiverPort(source.receiver_port)) source.receiver_port = defaultReceiverPortForProtocol(name);
    source.src_ip = "";
    return;
  }
  if (name === "snmptrap") {
    source.transport = "udp";
    if (isDefaultReceiverPort(source.receiver_port)) source.receiver_port = defaultReceiverPortForProtocol(name);
    if (!source.snmp_version) source.snmp_version = "v2c";
    if (!source.snmp_community) source.snmp_community = "public";
    if (!source.snmp_timeout_ms) source.snmp_timeout_ms = 2000;
    source.src_ip = "";
    return;
  }
  if (!transportOptions.value.some((option) => option.value === source.transport)) source.transport = "udp";
  if (!showsFraming.value) source.syslog_framing = "lf";
  if (name === "syslog" && isDefaultReceiverPort(source.receiver_port)) {
    source.receiver_port = defaultReceiverPortForProtocol(name, source.transport);
  }
  if (name === "raw" && !source.raw_encoding) source.raw_encoding = "text";
  normalizeSourceIP();
}

function normalizeSourceIP() {
  if (showsSourceIP.value) {
    if (!source.src_ip) source.src_ip = "10.20.30.40";
    return;
  }
  source.src_ip = "";
}

function onTransportChange() {
  if (isDefaultReceiverPort(source.receiver_port)) {
    source.receiver_port = defaultReceiverPortForProtocol(protocol.value, source.transport);
  }
  if (!showsFraming.value) source.syslog_framing = "lf";
  normalizeSourceIP();
}

function onHTTPSchemeChange() {
  source.transport = source.http_scheme;
  const port = Number(source.receiver_port) || 0;
  if (isDefaultReceiverPort(port) || port === 80) source.receiver_port = source.http_scheme === "https" ? 443 : 80;
}

function setTLSToggle(value: boolean) {
  if (protocolTLSIsAlwaysOn(protocol.value)) return;
  if (protocol.value === "http") {
    source.http_scheme = value ? "https" : "http";
    onHTTPSchemeChange();
    return;
  }
  if (protocolTLSFollowsTransport(protocol.value)) {
    source.transport = value ? "tls" : "tcp";
    onTransportChange();
    return;
  }
  source.tls_enabled = value;
}

function onJDBCDriverChange() {
  source.jdbc_driver = normalizeJDBCDriver(source.jdbc_driver);
  if (isDefaultReceiverPort(source.jdbc_port)) source.jdbc_port = defaultJDBCPort(source.jdbc_driver);
}

watch(
  () => source.protocol,
  () => applyProtocolDefaults()
);
</script>

<template>
  <div class="source-tabs tpl-send-tabs">
    <button
      v-for="tab in sendTabs"
      :key="tab.value"
      class="source-tab"
      type="button"
      :class="{ active: activeSendTab === tab.value }"
      @click="sendTab = tab.value"
    >
      {{ tab.label }}
    </button>
  </div>

  <div v-show="activeSendTab === 'conn'" class="tpl-send-dialog-body">
    <label class="tpl-field">
      <span>Протокол</span>
      <AppSelect v-model="source.protocol" :options="protocolOptions" aria-label="Протокол" />
    </label>
    <label v-if="showsTLSToggle" class="load-toggle-field">
      <span class="toggle-label-with-help">
        TLS
        <AppTooltip :text="tlsToggleHint" placement="bottom"><CircleHelp :size="15" /></AppTooltip>
      </span>
      <input
        :checked="usesTLS"
        :disabled="tlsToggleLocked"
        type="checkbox"
        @change="setTLSToggle(($event.target as HTMLInputElement).checked)"
      />
      <span class="toggle-switch"></span>
    </label>

    <template v-if="isNetworkProtocol || protocol === 'netflow'">
      <label v-if="showsTransport" class="tpl-field">
        <span>Транспорт</span>
        <AppSelect
          v-model="source.transport"
          :options="transportOptions"
          :disabled="protocol === 'beats'"
          aria-label="Транспорт"
          @change="onTransportChange"
        />
      </label>
      <label class="tpl-field">
        <span>IP назначения</span>
        <input v-model="source.receiver_host" placeholder="192.0.2.10" aria-label="IP назначения" />
      </label>
      <label class="tpl-field">
        <span>Порт назначения</span>
        <input v-model.number="source.receiver_port" type="text" inputmode="numeric" aria-label="Порт назначения" />
      </label>
      <label v-if="protocol !== 'snmptrap'" class="tpl-field">
        <span>IP источника</span>
        <input v-model="source.src_ip" :disabled="!showsSourceIP" placeholder="10.20.30.40" />
      </label>
      <label v-if="protocol !== 'netflow'" class="tpl-field">
        <span>Имя хоста</span>
        <input v-model="source.hostname" placeholder="epsgen" />
      </label>
      <label class="tpl-field">
        <span>Порт источника</span>
        <input v-model.number="source.source_port" type="text" inputmode="numeric" placeholder="авто" />
      </label>
      <label v-if="supportsUDPLimit" class="tpl-field">
        <span class="toggle-label-with-help">
          UDP payload, B
          <AppTooltip
            text="0 отключает лимит. Для syslog учитывается перевод строки, для raw — размер после декодирования."
            placement="bottom"
          >
            <CircleHelp :size="15" />
          </AppTooltip>
        </span>
        <input v-model.number="source.udp_max_payload_bytes" type="text" inputmode="numeric" placeholder="1400" />
      </label>
      <label v-if="supportsUDPLimit && Number(source.udp_max_payload_bytes) > 0" class="tpl-field">
        <span>При превышении</span>
        <AppSelect
          v-model="source.udp_oversize_policy"
          :options="udpOversizeOptions"
          aria-label="Поведение при превышении UDP payload"
        />
      </label>
      <label v-if="showsFraming" class="tpl-field">
        <span>Фрейминг</span>
        <AppSelect v-model="source.syslog_framing" :options="syslogFramingOptions" aria-label="Фрейминг" />
      </label>
      <label v-if="protocol === 'raw'" class="tpl-field">
        <span>Кодировка</span>
        <AppSelect v-model="source.raw_encoding" :options="rawEncodingOptions" aria-label="Кодировка" />
      </label>
      <label v-if="protocol === 'raw' && source.raw_encoding === 'text'" class="tpl-field">
        <span>Кодек</span>
        <AppSelect v-model="source.raw_codec" :options="rawCodecOptions" aria-label="Кодек raw" />
      </label>
      <label v-if="protocol === 'netflow'" class="tpl-field">
        <span>Версия NetFlow</span>
        <AppSelect v-model="source.netflow_version" :options="netflowVersionOptions" aria-label="Версия NetFlow" />
      </label>
      <label v-if="protocol === 'netflow'" class="tpl-field">
        <span>Интервал шаблона</span>
        <input v-model.number="source.netflow_template_interval" type="text" inputmode="numeric" />
      </label>
    </template>

    <template v-else-if="protocol === 'jdbc'">
      <label class="tpl-field">
        <span>Driver</span>
        <AppSelect
          v-model="source.jdbc_driver"
          :options="jdbcDriverOptions"
          aria-label="Driver"
          @change="onJDBCDriverChange"
        />
      </label>
      <label class="tpl-field">
        <span>IP назначения</span>
        <input v-model="source.jdbc_host" placeholder="192.0.2.10" />
      </label>
      <label class="tpl-field">
        <span>Порт назначения</span>
        <input v-model.number="source.jdbc_port" type="text" inputmode="numeric" />
      </label>
      <label class="tpl-field">
        <span>База данных</span>
        <input v-model="source.jdbc_database" placeholder="security_events" />
      </label>
      <label class="tpl-field">
        <span>Таблица</span>
        <input v-model="source.jdbc_table" placeholder="public.table" />
      </label>
      <label class="tpl-field">
        <span>Пользователь</span>
        <input v-model="source.jdbc_username" placeholder="epsgen" />
      </label>
      <label class="tpl-field">
        <span>Пароль</span>
        <AppPasswordInput v-model="source.jdbc_password" aria-label="Пароль базы данных" />
      </label>
    </template>

    <template v-else-if="protocol === 'http'">
      <label class="tpl-field">
        <span>IP назначения</span>
        <input v-model="source.receiver_host" placeholder="192.0.2.10" />
      </label>
      <label class="tpl-field">
        <span>Порт назначения</span>
        <input v-model.number="source.receiver_port" type="text" inputmode="numeric" />
      </label>
      <label class="tpl-field">
        <span>Схема</span>
        <AppSelect
          v-model="source.http_scheme"
          :options="httpSchemeOptions"
          aria-label="Схема"
          @change="onHTTPSchemeChange"
        />
      </label>
      <label class="tpl-field">
        <span>Метод</span>
        <AppSelect v-model="source.http_method" :options="httpMethodOptions" aria-label="Метод" />
      </label>
      <label class="tpl-field">
        <span>Path</span>
        <input v-model="source.http_path" placeholder="/api/events" />
      </label>
      <label class="tpl-field">
        <span>Timeout, ms</span>
        <input v-model.number="source.http_timeout_ms" type="text" inputmode="numeric" placeholder="по умолчанию" />
      </label>
      <label class="load-toggle-field">
        <span>Follow redirects</span>
        <input v-model="source.http_follow_redirects" type="checkbox" />
        <span class="toggle-switch"></span>
      </label>
    </template>

    <template v-else-if="protocol === 'kafka'">
      <label class="tpl-field">
        <span>Брокер</span>
        <input v-model="source.kafka_broker" placeholder="kafka-1:9092" />
      </label>
      <label class="tpl-field">
        <span>Топик</span>
        <input v-model="source.kafka_topic" placeholder="epsgen" />
      </label>
      <label class="tpl-field">
        <span>Client ID</span>
        <input v-model="source.kafka_client_id" placeholder="epsgen" />
      </label>
      <label class="tpl-field">
        <span class="toggle-label-with-help">
          Механизм SASL
          <AppTooltip :text="kafkaAuthHint" placement="bottom"><CircleHelp :size="15" /></AppTooltip>
        </span>
        <AppSelect v-model="source.kafka_auth_mode" :options="kafkaAuthOptions" aria-label="Механизм SASL" />
      </label>
      <label v-if="kafkaSASLEnabled" class="tpl-field">
        <span>Пользователь</span>
        <input v-model="source.kafka_auth_username" placeholder="kafka-user" />
      </label>
      <label v-if="kafkaSASLEnabled" class="tpl-field">
        <span>Пароль</span>
        <AppPasswordInput v-model="source.kafka_auth_password" aria-label="Пароль Kafka" />
      </label>
      <label class="tpl-field">
        <span>Сжатие</span>
        <AppSelect
          v-model="source.kafka_compression"
          :options="kafkaCompressionOptions"
          aria-label="Kafka compression"
        />
      </label>
      <label class="tpl-field">
        <span>Acks</span>
        <AppSelect v-model="source.kafka_acks" :options="kafkaAcksOptions" aria-label="Kafka acks" />
      </label>
    </template>

    <template v-if="protocol === 'snmptrap'">
      <label class="tpl-field">
        <span>Версия SNMP</span>
        <AppSelect v-model="source.snmp_version" :options="snmpVersionOptions" aria-label="Версия SNMP" />
      </label>
      <label class="tpl-field">
        <span>Community</span>
        <input v-model="source.snmp_community" placeholder="public" />
      </label>
      <label class="tpl-field tpl-field-wide">
        <span>Trap OID</span>
        <input v-model="source.snmp_trap_oid" placeholder="1.3.6.1.6.3.1.1.5.1" />
      </label>
      <label class="tpl-field tpl-field-wide">
        <span>Message OID</span>
        <input v-model="source.snmp_message_oid" placeholder="1.3.6.1.4.1.99999.1" />
      </label>
      <label class="tpl-field tpl-field-wide">
        <span>Enterprise OID (v1)</span>
        <input v-model="source.snmp_enterprise_oid" placeholder="1.3.6.1.4.1.99999" />
      </label>
      <label class="tpl-field">
        <span>Agent Address (v1)</span>
        <input v-model="source.snmp_agent_address" placeholder="10.10.10.10" />
      </label>
      <label class="tpl-field">
        <span>Timeout, ms</span>
        <input v-model.number="source.snmp_timeout_ms" type="text" inputmode="numeric" placeholder="2000" />
      </label>
    </template>

    <slot name="conn-extra" />
  </div>

  <div v-show="activeSendTab === 'http'" class="tpl-send-dialog-body">
    <label class="tpl-field tpl-field-wide">
      <span>Headers</span>
      <CodeEditor v-model="source.http_headers" language="json" min-height="104px" />
    </label>
    <label class="tpl-field tpl-field-wide">
      <span>Query</span>
      <CodeEditor v-model="source.http_query" language="json" min-height="104px" />
    </label>
  </div>

  <div v-show="activeSendTab === 'meta'" class="tpl-send-dialog-body">
    <label class="tpl-field">
      <span>Namespace</span>
      <input v-model="source.beats_namespace" />
    </label>
    <label class="tpl-field">
      <span>Beat</span>
      <input v-model="source.beats_beat" placeholder="winlogbeat" />
    </label>
    <label class="tpl-field">
      <span>Версия</span>
      <input v-model="source.beats_version" placeholder="8.19.22" />
    </label>
    <label class="tpl-field">
      <span>Кодек</span>
      <AppSelect v-model="source.beats_codec" :options="beatsCodecOptions" aria-label="Кодек Beats" />
    </label>
  </div>

  <div v-show="activeSendTab === 'tls'" class="tpl-send-dialog-body">
    <label class="tpl-field">
      <span>TLS server name</span>
      <input v-model="source.tls_server_name" placeholder="collector.local" />
    </label>
    <label class="load-toggle-field">
      <span>Не проверять сертификат</span>
      <input v-model="insecureSkipVerify" type="checkbox" />
      <span class="toggle-switch"></span>
    </label>
    <p class="tpl-hint tpl-field-wide">
      Сертификаты необязательны: без них соединение проверяется по системным корневым центрам.
    </p>
    <label v-if="tlsAllowsCA" class="tpl-field tpl-field-wide">
      <span>Сертификат CA</span>
      <textarea
        v-model="source.tls_ca_cert_pem"
        class="source-cert-input"
        rows="4"
        spellcheck="false"
        placeholder="-----BEGIN CERTIFICATE-----"
      ></textarea>
    </label>
    <p v-else class="tpl-hint tpl-field-wide">Драйвер oracle не принимает собственный сертификат CA.</p>
    <template v-if="tlsAllowsClientCert">
      <label class="tpl-field tpl-field-wide">
        <span>Клиентский сертификат</span>
        <textarea
          v-model="source.tls_client_cert_pem"
          class="source-cert-input"
          rows="4"
          spellcheck="false"
          placeholder="-----BEGIN CERTIFICATE-----"
        ></textarea>
      </label>
      <label class="tpl-field tpl-field-wide">
        <span>Приватный ключ</span>
        <textarea
          v-model="source.tls_client_key_pem"
          class="source-cert-input"
          rows="4"
          spellcheck="false"
          placeholder="-----BEGIN PRIVATE KEY-----"
        ></textarea>
      </label>
    </template>
    <p v-else class="tpl-hint tpl-field-wide">
      Драйвер {{ source.jdbc_driver || "postgres" }} не поддерживает клиентские сертификаты.
    </p>
  </div>
</template>
