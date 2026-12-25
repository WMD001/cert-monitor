import fs from 'node:fs';
import path from 'node:path';
import { DatabaseSync, type StatementSync } from 'node:sqlite';
import { MIGRATIONS } from './schema.js';

export type SqlParam = string | number | bigint | null | Uint8Array;

/**
 * node:sqlite 只接受 null / number / bigint / string / Uint8Array，
 * 这里统一把 boolean 转成 0/1、undefined 转成 null。
 */
function normalize(params: unknown[]): SqlParam[] {
  return params.map((param) => {
    if (param === undefined || param === null) return null;
    if (typeof param === 'boolean') return param ? 1 : 0;
    if (param instanceof Date) return param.toISOString();
    if (typeof param === 'number' || typeof param === 'bigint' || typeof param === 'string') {
      return param;
    }
    if (param instanceof Uint8Array) return param;
    return String(param);
  });
}

export class Db {
  private readonly db: DatabaseSync;
  private readonly statements = new Map<string, StatementSync>();

  constructor(file: string) {
    if (file !== ':memory:') {
      fs.mkdirSync(path.dirname(file), { recursive: true });
    }
    this.db = new DatabaseSync(file);
    this.db.exec('PRAGMA journal_mode = WAL;');
    this.db.exec('PRAGMA foreign_keys = ON;');
    this.db.exec('PRAGMA busy_timeout = 5000;');
  }

  private prepare(sql: string): StatementSync {
    const cached = this.statements.get(sql);
    if (cached) return cached;
    const statement = this.db.prepare(sql);
    this.statements.set(sql, statement);
    return statement;
  }

  exec(sql: string): void {
    this.db.exec(sql);
  }

  run(sql: string, params: unknown[] = []): void {
    this.prepare(sql).run(...normalize(params));
  }

  insert(sql: string, params: unknown[] = []): number {
    const result = this.prepare(sql).run(...normalize(params));
    return Number(result.lastInsertRowid);
  }

  get<T>(sql: string, params: unknown[] = []): T | undefined {
    return this.prepare(sql).get(...normalize(params)) as T | undefined;
  }

  all<T>(sql: string, params: unknown[] = []): T[] {
    return this.prepare(sql).all(...normalize(params)) as T[];
  }

  transaction<T>(fn: () => T): T {
    this.db.exec('BEGIN');
    try {
      const result = fn();
      this.db.exec('COMMIT');
      return result;
    } catch (error) {
      this.db.exec('ROLLBACK');
      throw error;
    }
  }

  close(): void {
    this.statements.clear();
    this.db.close();
  }
}

/** 按序执行迁移，已应用的版本跳过 */
export function migrate(db: Db): void {
  db.exec(`
    CREATE TABLE IF NOT EXISTS schema_migrations (
      version    INTEGER PRIMARY KEY,
      applied_at TEXT NOT NULL
    );
  `);

  const row = db.get<{ version: number | null }>(
    'SELECT MAX(version) AS version FROM schema_migrations',
  );
  const current = row?.version ?? 0;

  MIGRATIONS.forEach((sql, index) => {
    const version = index + 1;
    if (version <= current) return;
    db.transaction(() => {
      db.exec(sql);
      db.run('INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)', [
        version,
        new Date().toISOString(),
      ]);
    });
  });
}
