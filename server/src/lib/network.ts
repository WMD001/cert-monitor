import net from 'node:net';

/**
 * 判断是否为内网/保留地址。
 *
 * 监控器本质是主动连接任意地址，开放给外部用户时必须拦截私网与元数据地址，
 * 否则就等于提供了一个内网代理扫描器。
 */

/** IPv4 私网与保留网段 */
function isPrivateIpv4(address: string): boolean {
  const parts = address.split('.').map((part) => Number(part));
  const [a, b] = parts as [number, number, number, number];
  if (a === 10 || a === 127 || a === 0) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  if (a === 192 && b === 168) return true;
  if (a === 169 && b === 254) return true;
  if (a === 100 && b >= 64 && b <= 127) return true;
  if (a >= 224) return true;
  return false;
}

/**
 * 把 IPv6 地址展开成 8 组十六进制。
 *
 * `::ffff:169.254.169.254` 这类地址里嵌着点分十进制，
 * 先把它换算成两组十六进制，再按 `::` 补零展开。
 */
function normalizeIpv6(address: string): string[] | null {
  let text = address.toLowerCase();

  const dotted = text.match(/(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/);
  if (dotted) {
    const high = ((Number(dotted[1]) << 8) | Number(dotted[2])).toString(16).padStart(4, '0');
    const low = ((Number(dotted[3]) << 8) | Number(dotted[4])).toString(16).padStart(4, '0');
    text = `${text.slice(0, dotted.index)}${high}:${low}`;
  }

  if (!text.includes(':')) return null;

  const halves = text.split('::');
  let groups: string[];
  if (halves.length === 1) {
    groups = text.split(':');
  } else if (halves.length === 2) {
    const left = halves[0] ? halves[0].split(':') : [];
    const right = halves[1] ? halves[1].split(':') : [];
    const fill = 8 - left.length - right.length;
    if (fill < 0) return null;
    groups = [...left, ...Array<string>(fill).fill('0'), ...right];
  } else {
    return null;
  }

  if (groups.length !== 8) return null;
  // 补齐成 4 位十六进制，便于统一比较
  return groups.map((group) => group.padStart(4, '0'));
}

/**
 * 取出 IPv6 地址里内嵌的 IPv4。
 *
 * 覆盖三类写法：
 * - IPv4-mapped   `::ffff:169.254.169.254`
 * - IPv4-compatible（已废弃）`::169.254.169.254`
 * - NAT64         `64:ff9b::169.254.169.254`
 *
 * 这类地址本质上就是一个 IPv4，只是套了个 IPv6 的壳，
 * 只看 IPv6 的前缀会把它当成公网地址放过去——云元数据端点就是这么绕进来的。
 */
function embeddedIpv4(groups: string[]): string | null {
  const isZero = (group: string): boolean => group === '0000';
  const firstFiveZero = groups.slice(0, 5).every(isZero);
  const sixZero = groups.slice(0, 6).every(isZero);
  const isNat64 =
    groups[0] === '0064' &&
    groups[1] === 'ff9b' &&
    groups.slice(2, 6).every(isZero);

  const mapped = firstFiveZero && groups[5] === 'ffff';
  const compatible = sixZero;
  if (!mapped && !compatible && !isNat64) return null;

  const high = Number.parseInt(groups[6]!, 16);
  const low = Number.parseInt(groups[7]!, 16);
  if (!Number.isFinite(high) || !Number.isFinite(low)) return null;
  return [high >> 8, high & 0xff, low >> 8, low & 0xff].join('.');
}

export function isPrivateAddress(address: string): boolean {
  const version = net.isIP(address);

  if (version === 4) {
    return isPrivateIpv4(address);
  }

  if (version === 6) {
    const groups = normalizeIpv6(address);
    if (!groups) return false;

    // 内嵌 IPv4 的写法按 IPv4 规则判断
    const embedded = embeddedIpv4(groups);
    if (embedded) return isPrivateIpv4(embedded);

    const first = Number.parseInt(groups[0]!, 16);
    if (!Number.isFinite(first)) return false;

    // fe80::/10 链路本地
    if ((first & 0xffc0) === 0xfe80) return true;
    // fc00::/7 唯一本地地址
    if ((first & 0xfe00) === 0xfc00) return true;
    // fec0::/10 站点本地地址（已废弃但仍可能在内网出现）
    if ((first & 0xffc0) === 0xfec0) return true;

    return false;
  }

  // 不是 IP 字面量（域名），交给上层判断
  return false;
}
