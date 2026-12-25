import { test } from 'node:test';
import assert from 'node:assert/strict';
import { parseNumberField, parseOptionalNumberField, RANGES } from './validation.js';

test('正常数字能解析出来', () => {
  const result = parseNumberField('443', RANGES.port);
  assert.equal(result.ok, true);
  assert.equal(result.ok && result.value, 443);
});

test('空值给出中文提示而不是把 0 当成合法值', () => {
  const result = parseNumberField('', RANGES.port);
  assert.equal(result.ok, false);
  assert.equal(result.ok ? '' : result.error, '端口不能为空');
});

test('非数字与小数被拦下', () => {
  const notNumber = parseNumberField('abc', RANGES.port);
  assert.equal(notNumber.ok, false);
  assert.match(notNumber.ok ? '' : notNumber.error, /必须是数字/);

  const decimal = parseNumberField('44.5', RANGES.port);
  assert.equal(decimal.ok, false);
  assert.match(decimal.ok ? '' : decimal.error, /必须是整数/);
});

test('超出范围时提示范围', () => {
  const low = parseNumberField('0', RANGES.port);
  assert.equal(low.ok, false);
  assert.match(low.ok ? '' : low.error, /需要在 1 到 65535 之间/);

  const high = parseNumberField('70000', RANGES.port);
  assert.equal(high.ok, false);
  assert.match(high.ok ? '' : high.error, /需要在 1 到 65535 之间/);
});

test('可选数值留空表示不设置', () => {
  const result = parseOptionalNumberField('  ', RANGES.thresholdDays);
  assert.equal(result.ok, true);
  assert.equal(result.ok && result.value, null);
});

test('可选数值填了就校验范围', () => {
  const result = parseOptionalNumberField('30', RANGES.thresholdDays);
  assert.equal(result.ok, true);
  assert.equal(result.ok && result.value, 30);

  const bad = parseOptionalNumberField('400', RANGES.thresholdDays);
  assert.equal(bad.ok, false);
});

test('检查周期范围与后端一致', () => {
  assert.equal(parseNumberField('5', RANGES.frequencyMinutes).ok, true);
  assert.equal(parseNumberField('4', RANGES.frequencyMinutes).ok, false);
  assert.equal(parseNumberField('43200', RANGES.frequencyMinutes).ok, true);
  assert.equal(parseNumberField('43201', RANGES.frequencyMinutes).ok, false);
});
