-- 0069_benchmark_container_host: スキーマ版 69。
-- 試行の記録に、判定のコンテナの実行環境の手元（docker info の Architecture と MemTotal〔バイト〕）を足す。
-- 手元のアーキテクチャが違う成績は、時間切れの起き方が違いうるものとして読む。読めなかった試行は空と NULL。
ALTER TABLE benchmark_trial ADD COLUMN docker_architecture TEXT NOT NULL DEFAULT '';
ALTER TABLE benchmark_trial ADD COLUMN docker_mem_total INTEGER;
