import net from 'node:net';

/** 解析出的单个监控目标 */
export interface BulkTarget {
  host: string;
  port: number;
  name: string;
}

/** 无法解析的条目及原因 */
export interface BulkInvalid {
  input: string;
  reason: string;
}

export interface BulkParseResult {
  /** 有效条目数（含被判定为重复的） */
  total: number;
  /** 去重后可直接导入的目标 */
  targets: BulkTarget[];
  /** 与前面重复而被跳过的原始文本 */
  duplicates: string[];
  /** 格式非法的条目 */
  invalid: BulkInvalid[];
  /** 是否因为超过上限被截断 */
  truncated: boolean;
}

export interface ParseOptions {
  /** 未显式指定端口时使用的默认端口 */
  defaultPort: number;
  /** 默认名称前缀；为空时用 host 本身作为名称 */
  defaultName?: string;
  /** 单次导入上限，防止误粘贴超大文件 */
  maxEntries?: number;
}

/**
 * 条目分隔符：逗号、中文逗号、分号、顿号、制表符与任意空白。
 * 一行内出现多个分隔符时，视为多个条目。
 */
const SEPARATOR = /[\s,，;；、]+/;

/** 协议前缀：形如 `https://`、`ftp://` */
const SCHEME = /^([A-Za-z][A-Za-z0-9+.-]*):\/\//;

/** 本工具只做 HTTPS 证书监控，其它协议一律拒绝 */
const SUPPORTED_SCHEMES = new Set(['http', 'https']);

/** 判断主机名是否合法。支持 IP、单段内网主机名与多级域名 */
export function isValidHost(host: string): boolean {
  if (!host || host.length > 253) return false;
  if (net.isIP(host) !== 0) return true;
  if (!/^[A-Za-z0-9._-]+$/.test(host)) return false;

  const labels = host.split('.');
  return labels.every(
    (label) =>
      label.length > 0 &&
      label.length <= 63 &&
      !label.startsWith('-') &&
      !label.endsWith('-'),
  );
}

function parsePort(value: string): number | null {
  if (!/^\d{1,5}$/.test(value)) return null;
  const port = Number(value);
  return port >= 1 && port <= 65_535 ? port : null;
}

/**
 * 去掉行内注释。
 *
 * 规则：
 * - `#` 出现在行首或空白之后 → 从这里开始是注释
 * - `#` 紧跟在其它字符后面 → 是 URL 的片段标识符（如 `a.com/p#top`），保留
 * - `//` 出现在行首且后面跟着空白 → 整行注释
 * - `//` 出现在空白之后 → 从这里开始是注释
 * - `://` → 协议前缀，不是注释
 * - 行首的 `//example.com` → 协议相对地址，不是注释
 */
export function stripComment(line: string): string {
  for (let index = 0; index < line.length; index += 1) {
    const char = line[index];

    if (char === '#') {
      const prev = index > 0 ? (line[index - 1] ?? '') : '';
      if (index === 0 || /\s/.test(prev)) return line.slice(0, index);
      continue;
    }

    if (char === '/' && line[index + 1] === '/') {
      const prev = index > 0 ? (line[index - 1] ?? '') : '';
      const next = line[index + 2] ?? '';
      if (index === 0) {
        // 行首的 // 后面跟空白才是注释，否则是协议相对地址
        if (next === '' || /\s/.test(next)) return '';
        continue;
      }
      if (/\s/.test(prev)) return line.slice(0, index);
      if (prev === ':') continue;
      continue;
    }
  }

  return line;
}

interface ParsedAuthority {
  host: string;
  port: number;
}

/**
 * 解析单个条目的主机与端口。
 *
 * 支持的写法：
 * - `example.com`                      域名，端口取默认值
 * - `example.com:8443`                 指定端口
 * - `[::1]:8443`                       IPv6 字面量加端口
 * - `https://example.com/`             完整网址，协议、路径与结尾斜杠都会被忽略
 * - `https://example.com:8443/path`    完整网址带端口
 * - `//example.com`                    协议相对地址
 *
 * 端口的取法：条目里写了端口就以条目为准，否则用导入时设置的默认端口。
 * 协议只用来校验，不参与端口推断——本工具监控的是 HTTPS。
 */
function parseEntry(entry: string, defaultPort: number): ParsedAuthority | { error: string } {
  let value = entry;

  const scheme = value.match(SCHEME);
  if (scheme) {
    const name = scheme[1]!.toLowerCase();
    if (!SUPPORTED_SCHEMES.has(name)) {
      return { error: `只支持 http/https 协议（当前为 ${name}://）` };
    }
    value = value.slice(scheme[0].length);
  } else if (value.startsWith('//')) {
    value = value.slice(2);
  }

  // 路径、查询串与片段只保留主机与端口
  const cut = value.search(/[/?#]/);
  if (cut !== -1) value = value.slice(0, cut);

  let host: string;
  let port = defaultPort;

  if (value.startsWith('[')) {
    // IPv6 字面量：[::1] 或 [::1]:8443
    const close = value.indexOf(']');
    if (close === -1) {
      return { error: 'IPv6 地址缺少右括号' };
    }
    host = value.slice(1, close);
    const tail = value.slice(close + 1);
    if (tail.startsWith(':')) {
      const raw = tail.slice(1);
      const parsed = parsePort(raw);
      if (parsed === null) {
        return { error: portReason(raw) };
      }
      port = parsed;
    } else if (tail) {
      return { error: 'IPv6 地址后存在多余内容' };
    }
  } else {
    const first = value.indexOf(':');
    const last = value.lastIndexOf(':');
    if (first !== -1 && first === last) {
      const raw = value.slice(last + 1);
      const parsed = parsePort(raw);
      if (parsed === null) {
        return { error: portReason(raw) };
      }
      host = value.slice(0, last);
      port = parsed;
    } else {
      // 出现多个冒号时按裸 IPv6 处理
      host = value;
    }
  }

  host = host.replace(/\.$/, '').toLowerCase();

  if (!host) {
    return { error: '网址缺少主机名' };
  }
  if (!isValidHost(host)) {
    return { error: '域名格式不合法：只允许字母、数字、点、横线与下划线' };
  }

  return { host, port };
}

/** 端口不合法时的具体原因 */
function portReason(raw: string): string {
  if (/^\d+$/.test(raw)) {
    return `端口号超出范围（1-65535）：${raw}`;
  }
  return `端口号不合法：${raw || '（空）'}，应为 1-65535 的数字`;
}

/**
 * 解析批量导入文本。
 *
 * 支持的写法：
 * - `example.com`                      域名，端口取默认值，名称取域名
 * - `example.com:8443`                 指定端口
 * - `[::1]:8443`                       IPv6 字面量加端口
 * - `https://example.com/`             完整网址，协议、路径与结尾斜杠会被忽略
 * - `https://example.com:8443/path`    完整网址带端口
 * - `//example.com`                    协议相对地址
 * - `官网=example.com`                 显式指定名称（用等号分隔，避免与逗号分隔冲突）
 * - `example.com:8443  官网`           同一行可用空格或逗号放多个条目
 * - `# 注释` 或 `// 注释`              注释行会被忽略，行内 `#` 之后的内容也会被忽略
 */
export function parseBulkInput(text: string, options: ParseOptions): BulkParseResult {
  const defaultPort = options.defaultPort;
  const maxEntries = options.maxEntries ?? 500;

  const targets: BulkTarget[] = [];
  const duplicates: string[] = [];
  const invalid: BulkInvalid[] = [];
  const seen = new Set<string>();
  let total = 0;
  let truncated = false;

  const lines = text.split(/\r\n|\r|\n/);

  for (const rawLine of lines) {
    const line = stripComment(rawLine).trim();
    if (!line) continue;

    for (const token of line.split(SEPARATOR)) {
      const entry = token.trim();
      if (!entry) continue;

      if (total >= maxEntries) {
        truncated = true;
        break;
      }
      total += 1;

      // 名称：名称=目标
      let name = options.defaultName ?? '';
      let rest = entry;
      const equals = entry.indexOf('=');
      if (equals > 0) {
        const candidate = entry.slice(0, equals).trim();
        // 名称里不允许出现协议、斜杠与冒号，
        // 否则 `https://a.com/?x=y` 里的查询串会被误当成名称
        if (candidate && !/[:/]/.test(candidate)) {
          name = candidate;
          rest = entry.slice(equals + 1).trim();
        }
      }

      const parsed = parseEntry(rest, defaultPort);
      if ('error' in parsed) {
        invalid.push({ input: entry, reason: parsed.error });
        continue;
      }

      const key = `${parsed.host}:${parsed.port}`;
      if (seen.has(key)) {
        duplicates.push(entry);
        continue;
      }
      seen.add(key);

      targets.push({ host: parsed.host, port: parsed.port, name: name || parsed.host });
    }

    if (truncated) break;
  }

  return { total, targets, duplicates, invalid, truncated };
}
