import { config } from './config.js';
import { buildApp } from './app.js';
import { Db, migrate } from './db/database.js';
import { Scheduler } from './scheduler/scheduler.js';

const db = new Db(config.dbPath);
migrate(db);

const app = await buildApp(db);
const scheduler = new Scheduler(db);
scheduler.start();

await app.listen({ host: config.host, port: config.port });

app.log.info(
  `证书监控服务已启动 http://${config.host}:${config.port}（数据库：${config.dbPath}）`,
);

const shutdown = async (signal: string): Promise<void> => {
  app.log.info(`收到 ${signal}，正在关闭...`);
  scheduler.stop();
  await app.close();
  db.close();
  process.exit(0);
};

process.on('SIGINT', () => {
  void shutdown('SIGINT');
});
process.on('SIGTERM', () => {
  void shutdown('SIGTERM');
});
