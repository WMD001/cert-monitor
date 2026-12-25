import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isValidHost, parseBulkInput, stripComment } from './parseHosts.js';

const options = { defaultPort: 443 };

test('每行一个域名', () => {
  const result = parseBulkInput('example.com\nexample.org\n', options);
  assert.equal(result.targets.length, 2);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 443, name: 'example.com' });
  assert.equal(result.invalid.length, 0);
});

test('逗号 / 中文逗号 / 分号 / 空格分隔', () => {
  const result = parseBulkInput('a.com, b.com，c.com；d.com e.com', options);
  assert.deepEqual(
    result.targets.map((item) => item.host),
    ['a.com', 'b.com', 'c.com', 'd.com', 'e.com'],
  );
});

test('支持 host:port 形式', () => {
  const result = parseBulkInput('example.com:8443\n[::1]:9443', options);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 8443, name: 'example.com' });
  assert.deepEqual(result.targets[1], { host: '::1', port: 9443, name: '::1' });
});

test('支持 名称=域名 形式', () => {
  const result = parseBulkInput('官网=example.com', options);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 443, name: '官网' });
});

test('大小写与结尾点会被归一化', () => {
  const result = parseBulkInput('EXAMPLE.com.\n', options);
  assert.equal(result.targets[0]?.host, 'example.com');
});

test('重复项会被识别且只保留一份', () => {
  const result = parseBulkInput('example.com\nexample.com:443\nEXAMPLE.COM', options);
  assert.equal(result.targets.length, 1);
  assert.equal(result.duplicates.length, 2);
});

test('不同端口视为不同目标', () => {
  const result = parseBulkInput('example.com\nexample.com:8443', options);
  assert.equal(result.targets.length, 2);
});

test('注释行被忽略', () => {
  const result = parseBulkInput('# 备注\n// 另一条备注\nexample.com', options);
  assert.equal(result.total, 1);
  assert.equal(result.targets.length, 1);
});

test('非法条目被单独报出且不影响其它条目', () => {
  const result = parseBulkInput('example.com\n坏域名!\nexample.org:99999', options);
  assert.equal(result.targets.length, 1);
  assert.equal(result.invalid.length, 2);
  assert.match(result.invalid[0]?.reason ?? '', /^域名格式不合法/);
  assert.match(result.invalid[1]?.reason ?? '', /^端口号超出范围/);
});

test('含空格的片段会被拆成多个条目分别报出', () => {
  const result = parseBulkInput('坏 域名!', options);
  assert.equal(result.invalid.length, 2);
  assert.equal(result.targets.length, 0);
});

test('空输入返回空结果', () => {
  const result = parseBulkInput('   \n\n  ', options);
  assert.equal(result.total, 0);
  assert.equal(result.targets.length, 0);
});

test('超过上限时截断并标记', () => {
  const many = Array.from({ length: 10 }, (_, index) => `host${index}.com`).join('\n');
  const result = parseBulkInput(many, { defaultPort: 443, maxEntries: 5 });
  assert.equal(result.truncated, true);
  assert.equal(result.targets.length, 5);
});

test('主机名校验规则', () => {
  assert.equal(isValidHost('example.com'), true);
  assert.equal(isValidHost('localhost'), true);
  assert.equal(isValidHost('192.168.1.1'), true);
  assert.equal(isValidHost('::1'), true);
  assert.equal(isValidHost('bad host.com'), false);
  assert.equal(isValidHost('-lead.com'), false);
  assert.equal(isValidHost(''), false);
});

test('支持完整网址，协议与结尾斜杠被忽略', () => {
  const result = parseBulkInput(
    'https://lexusfuwuche.epwang.com.cn/ https://lexusdaibuche.epwang.com.cn/',
    options,
  );
  assert.equal(result.invalid.length, 0);
  assert.deepEqual(
    result.targets.map((item) => item.host),
    ['lexusfuwuche.epwang.com.cn', 'lexusdaibuche.epwang.com.cn'],
  );
  assert.deepEqual(result.targets[0], {
    host: 'lexusfuwuche.epwang.com.cn',
    port: 443,
    name: 'lexusfuwuche.epwang.com.cn',
  });
});

test('网址里的端口优先于默认端口', () => {
  const result = parseBulkInput('https://example.com:8443/', options);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 8443, name: 'example.com' });
});

test('网址的路径、查询串与片段被忽略', () => {
  const result = parseBulkInput(
    'https://example.com/a/b?x=1&y=2#top\nhttp://example.org/page',
    options,
  );
  assert.equal(result.invalid.length, 0);
  assert.deepEqual(
    result.targets.map((item) => `${item.host}:${item.port}`),
    ['example.com:443', 'example.org:443'],
  );
});

test('协议相对地址被接受', () => {
  const result = parseBulkInput('//example.com', options);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 443, name: 'example.com' });
});

test('不支持的协议会被拒绝并说明原因', () => {
  const result = parseBulkInput('ftp://example.com', options);
  assert.equal(result.targets.length, 0);
  assert.match(result.invalid[0]?.reason ?? '', /只支持 http\/https/);
});

test('支持 名称=网址 形式', () => {
  const result = parseBulkInput('官网=https://example.com/', options);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 443, name: '官网' });
});

test('网址查询串里的等号不会被误当成名称分隔符', () => {
  const result = parseBulkInput('https://example.com/?a=b', options);
  assert.equal(result.invalid.length, 0);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 443, name: 'example.com' });
});

test('带结尾斜杠的裸域名也能解析', () => {
  const result = parseBulkInput('example.com/', options);
  assert.deepEqual(result.targets[0], { host: 'example.com', port: 443, name: 'example.com' });
});

test('网址缺少主机名时给出明确原因', () => {
  const result = parseBulkInput('https://', options);
  assert.equal(result.targets.length, 0);
  assert.match(result.invalid[0]?.reason ?? '', /缺少主机名/);
});

test('端口不是数字时说明具体内容', () => {
  const result = parseBulkInput('example.com:abc', options);
  assert.match(result.invalid[0]?.reason ?? '', /端口号不合法：abc/);
});

test('行内注释会被忽略', () => {
  const result = parseBulkInput('example.com # 这是备注\nexample.org // 另一条', options);
  assert.equal(result.total, 2);
  assert.equal(result.targets.length, 2);
  assert.equal(result.invalid.length, 0);
});

test('注释剥离规则', () => {
  assert.equal(stripComment('# 整行注释'), '');
  assert.equal(stripComment('// 整行注释'), '');
  assert.equal(stripComment('example.com # 行内备注'), 'example.com ');
  assert.equal(stripComment('example.com // 行内备注'), 'example.com ');
  assert.equal(stripComment('https://example.com/a#top'), 'https://example.com/a#top');
  assert.equal(stripComment('//example.com'), '//example.com');
});
