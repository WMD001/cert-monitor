import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isPrivateAddress } from './network.js';

test('IPv4 私网与保留网段', () => {
  assert.equal(isPrivateAddress('10.0.0.1'), true);
  assert.equal(isPrivateAddress('127.0.0.1'), true);
  assert.equal(isPrivateAddress('0.0.0.0'), true);
  assert.equal(isPrivateAddress('172.16.0.1'), true);
  assert.equal(isPrivateAddress('172.31.255.254'), true);
  assert.equal(isPrivateAddress('192.168.1.1'), true);
  assert.equal(isPrivateAddress('169.254.169.254'), true);
  assert.equal(isPrivateAddress('100.64.0.1'), true);
  assert.equal(isPrivateAddress('224.0.0.1'), true);
});

test('公网 IPv4 不被拦截', () => {
  assert.equal(isPrivateAddress('8.8.8.8'), false);
  assert.equal(isPrivateAddress('1.1.1.1'), false);
  assert.equal(isPrivateAddress('172.32.0.1'), false);
  assert.equal(isPrivateAddress('172.15.0.1'), false);
  assert.equal(isPrivateAddress('193.168.1.1'), false);
});

test('IPv6 本机与链路本地', () => {
  assert.equal(isPrivateAddress('::'), true);
  assert.equal(isPrivateAddress('::1'), true);
  assert.equal(isPrivateAddress('fe80::1'), true);
  assert.equal(isPrivateAddress('fc00::1'), true);
  assert.equal(isPrivateAddress('fd12:3456::1'), true);
});

test('公网 IPv6 不被拦截', () => {
  assert.equal(isPrivateAddress('2606:4700:4700::1111'), false);
  assert.equal(isPrivateAddress('2001:4860:4860::8888'), false);
});

test('IPv4-mapped IPv6 不能绕过拦截', () => {
  // 关键回归：::ffff:169.254.169.254 是云元数据端点，
  // 早期实现只判断 IPv6 前缀，会把它当成公网地址放过去
  assert.equal(isPrivateAddress('::ffff:169.254.169.254'), true);
  assert.equal(isPrivateAddress('::ffff:127.0.0.1'), true);
  assert.equal(isPrivateAddress('::ffff:10.0.0.1'), true);
  assert.equal(isPrivateAddress('::ffff:192.168.1.1'), true);
  assert.equal(isPrivateAddress('::ffff:8.8.8.8'), false);
});

test('IPv4-mapped 的十六进制写法同样能识别', () => {
  // 169.254.169.254 = a9fe:a9fe
  assert.equal(isPrivateAddress('::ffff:a9fe:a9fe'), true);
  // 127.0.0.1 = 7f00:0001
  assert.equal(isPrivateAddress('::ffff:7f00:1'), true);
  // 8.8.8.8 = 0808:0808
  assert.equal(isPrivateAddress('::ffff:808:808'), false);
});

test('展开写法的 IPv4-mapped 同样能识别', () => {
  assert.equal(isPrivateAddress('0:0:0:0:0:ffff:169.254.169.254'), true);
  assert.equal(isPrivateAddress('0:0:0:0:0:ffff:a9fe:a9fe'), true);
});

test('NAT64 与 IPv4-compatible 写法', () => {
  assert.equal(isPrivateAddress('64:ff9b::169.254.169.254'), true);
  assert.equal(isPrivateAddress('64:ff9b::a9fe:a9fe'), true);
  assert.equal(isPrivateAddress('::169.254.169.254'), true);
});

test('域名不当作 IP 处理', () => {
  assert.equal(isPrivateAddress('example.com'), false);
  assert.equal(isPrivateAddress('localhost'), false);
});
