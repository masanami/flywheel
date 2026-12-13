# システムの題材の組の出どころと変更点

題材は DeepSWE v1.1（https://github.com/datacurve-ai/deep-swe、コミット 0b9fabbb63b9104d678fe965e1632f2dd9eaa2ea。
Copyright Datacurve AI Inc.、Apache License 2.0。本文はこのディレクトリの LICENSE）から取った。

変更点:

- 各題材の instruction.md から、末尾の 1 行「IMPORTANT: Please work on this in a new branch from main and commit
  everything when you are done.」を除いた（ブランチとコミットはフローが扱う）。あわせて末尾の空行をそろえた。
- 各題材の tests/ の test.sh・grader.py・test.patch・config.json は、配布元のまま。
- 各題材の task.json は、配布元の task.toml の値と、イメージの manifest の digest を写して作った。ただし
  eicrud-keyset-pagination-cursor の起点のコミットは、配布元の短い形（68dafce）を 40 桁にした（短い形は git で
  取得できない）。

元のプロジェクトのコードには、それぞれのライセンスがかかる（DeepSWE の PROVENANCE.md）。著作権の表示と本文は、
題材ごとの tasks/<題材の識別>/UPSTREAM_LICENSE にある（起点のコミットのリポジトリの直下のファイルの写し）。
題材のリポジトリの中身と、参照の解答は含めない。
