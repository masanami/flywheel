-- 0077_request_document_prototype_name: スキーマ版 77。
-- 要求の文書に、その試作の置き場（.flywheel/request-inbox/prototypes/<名前>/）の名前を持つ列を足す。
-- 作ったときに置き場があったものだけが持ち、ほかは NULL。既存の行は NULL のままで、さかのぼって結び付けない。
ALTER TABLE request_document ADD COLUMN prototype_name TEXT CHECK (prototype_name IS NULL OR prototype_name <> '');
