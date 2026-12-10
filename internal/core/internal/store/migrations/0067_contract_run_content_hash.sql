-- 0067_contract_run_content_hash: スキーマ版 67。
-- 委譲の実行（contract_run）に、フローの版の印（definition_content_sha256。定義の YAML・指示文・出力の型・つなぎのスクリプトの
-- 中身から作る 16 進の sha256）を足す。契約の出力の任意の欄 definition.content_sha256 を写す先で、出力に無ければ NULL のまま。
-- 過去の行は書き換えない（NULL）。
ALTER TABLE contract_run ADD COLUMN definition_content_sha256 TEXT;
