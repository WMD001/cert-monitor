import { test } from 'node:test';
import assert from 'node:assert/strict';
import { formatFrequency, relativeTime } from './utils.js';

function agoMs(ms: number): string {
  return new Date(Date.now() - ms).toISOString();
}

function inMs(ms: number): string {
  return new Date(Date.now() + ms).toISOString();
}

test('过去的时间显示「x 前」', () => {
  assert.equal(relativeTime(agoMs(5_000)), '刚刚');
  assert.equal(relativeTime(agoMs(5 * 60_000)), '5 分钟前');
  assert.equal(relativeTime(agoMs(3 * 3_600_000)), '3 小时前');
  assert.equal(relativeTime(agoMs(2 * 86_400_000)), '2 天前');
});

test('未来的时间显示「x 后」，不再一律显示「刚刚」', () => {
  // 关键回归：下次检测天然在未来，早期实现恒返回「刚刚」
  assert.equal(relativeTime(inMs(5 * 60_000)), '5 分钟后');
  assert.equal(relativeTime(inMs(3 * 3_600_000)), '3 小时后');
  assert.equal(relativeTime(inMs(2 * 86_400_000)), '2 天后');
});

test('不到一分钟的未来时间显示「即将」', () => {
  assert.equal(relativeTime(inMs(5_000)), '即将');
});

test('已经超期的时间显示过去，不会被误标成未来', () => {
  // 超期 5 分钟 -> 「5 分钟前」，不能显示成「5 分钟后」
  assert.equal(relativeTime(agoMs(5 * 60_000)), '5 分钟前');
  assert.doesNotMatch(relativeTime(agoMs(5 * 60_000)), /后/);
});

test('空值与非法值', () => {
  assert.equal(relativeTime(null), '从未');
  assert.equal(relativeTime(undefined), '从未');
  assert.equal(relativeTime('not-a-date'), '—');
});

test('超过 30 天显示具体日期', () => {
  const result = relativeTime(agoMs(60 * 86_400_000));
  assert.match(result, /^\d{4}\/\d{2}\/\d{2}$/);
});

test('检查周期转成可读描述', () => {
  assert.equal(formatFrequency(1440), '1 天');
  assert.equal(formatFrequency(60), '1 小时');
  assert.equal(formatFrequency(30), '30 分钟');
});
