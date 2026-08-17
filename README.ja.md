# dokoker

[English](README.md) | 日本語

> 名前は日本語の「どこかー」docker のもじり。あのイメージ、どこかーで使ってたっけ?

`docker compose` をラップし、各 compose プロジェクトがどのイメージを使うかを記録するツール。
記録から参照グラフを作り、どのプロジェクトからも参照されていない(オーファン)イメージを検出・削除できる。

`down --rmi all` してもベースイメージが残る、といった「誰も使っていないのに消せていないイメージ」を見つけるのが目的。

## 前提

- `docker` / `docker compose` / `docker context` が使えること

## インストール

[Releases](https://github.com/yukitaka/dokoker/releases) から各 OS のバイナリを取得するか:

```sh
go install github.com/yukitaka/dokoker@latest
```

またはソースから:

```sh
go build -o dokoker .
```

Nix (flake):

```sh
nix run github:yukitaka/dokoker -- orphans
nix profile install github:yukitaka/dokoker
```

## 使い方

```sh
# docker compose にそのままパススルー(exit code も維持)
dokoker compose up -d
dokoker compose -f other.yml -p myproj --profile debug up -d

# TUI: 全イメージを参照根拠(どのプロジェクト/構成/コンテナ/pin が
# いつ参照したか)付きで一覧し、複数選択して削除・pin できる
dokoker tui

# docker build / buildx のラッパー: -t/--tag をビルド産物の image ID と
# 共に記録し、compose 外で作る push 用・test 用タグをオーファンにしない
dokoker build -t myapp:latest .
dokoker buildx build -t registry.example.com/myapp:latest --push .

# 記録された プロジェクト → イメージ の参照グラフを表示
dokoker refs

# オーファンイメージの検出
dokoker orphans
dokoker orphans -q                # イメージIDのみ(xargs docker rmi などに)
dokoker orphans --min-age 24h     # 作成が新しいイメージを除外

# オーファンイメージを削除(確認プロンプトあり。-f でスキップ)
dokoker prune

# 記録では観測できないイメージを明示的に保護(build専用ベースなど)
dokoker pin golang:1.26
dokoker unpin golang:1.26

# プロジェクトの記録を破棄
dokoker forget myproj
```

## 参照の記録方式(inspect と compose 解析の突き合わせ)

`up` / `create` / `start` / `restart` / `run` / `build` / `pull` の成功後に、
2つの方法で参照を記録する:

| 参照クラス | 取得方法 | 照合キー |
|---|---|---|
| 実際に使った実体 | プロジェクトのコンテナを `docker inspect` | image ID (sha256) |
| プロジェクトが使う予定のもの | `compose config --images` を**全 profile 有効**で実行 | イメージ名(正規化) |
| compose 外でビルドしたもの | `dokoker build` / `dokoker buildx build` の `-t`/`--tag` | image ID (sha256) |
| build 専用・例外 | `dokoker pin` | 名前 or ID |

記録の階層:

```
docker context
  └─ compose プロジェクト
       ├─ observed configuration A  (compose.yml)          ← -f の組み合わせ単位
       ├─ observed configuration B  (compose.yml+gpu.yml)
       └─ services                                          ← 実行観測run 含む)
参照 = 全 observed configuration のイメージ名 ∪ 全 service の ID/名前 ∪ pin
```

- inspect 記録は**サービス単位で置き換え**る。リビルドで古くなったイメージ ID は
  そのサービスの次回起動時に記録から外れ、オーファン落ちする。今回の実行に
  現れなかったサービス(他 profile のもの)の記録は温存される。
- config 走査は**構成-f の組み合わせ)単位で置き換え**る。別の `-f` 組み合わせで
  起動しても、過去に観測した構成の記録は温存され、参照は全構成の和集合になる。
- config 走査は `config --profiles` で全 profile を列挙してから行うので、
  一度も起動していない profile 限定サービスのイメージ名も記録される。
  記録処理はユーザーのコマンド直後に同じシェル環境で走るため、
  `${TAG}` などの変数補間はコマンド実行時と同じに解決される。
- 名前照合は `:latest` 補完と `docker.io/library/` 除去で正規化して行う。
- build 記録は**タグ単位で置き換え**、照合は image ID で行うので、同じ ID を
  共有する別タグ(`docker tag` で付けたレジストリ用タグなど)も保護される。
  記録が参照根拠になるのは「そのタグが今もビルド産物の image を指している間」
  だけで、同じタグを再ビルド(dokoker 経由でなくても)またはタグを削除すると、
  置き換わった旧 image はオーファン落ちする。

## TUI

`dokoker tui` で全イメージを一覧し、行ごとに状態ORPHAN / in-use / pinned / refs:N
と最終参照日を表示。下部ペインにカーソル行の参照根拠(どのプロジェクトのどの構成が
いつ参照したか)を表示する。**削除は常にユーザーの選択と確認を経る**。

キー: `↑/↓` 移動 · `space` 選択 · `a` 全オーファン選択 · `n` 解除 ·
`o` オーファンのみ表示 · `p` pin/unpin · `d` 選択を削除(確認あり) · `r` 再読込 · `q` 終了

オーファン判定:

```
オーファン = 記録に image ID が無い
          AND repo:tag がどの記録名にも一致しない
          AND どのコンテナ(停止中含む)にも使われていない
          AND pin されていない
```

## 記録の保存先

優先順位:

1. `$DOKOKER_DATA_DIR`
2. `$XDG_DATA_HOME/dokoker`
3. OS ごとの標準データディレクトリ
   - Linux: `~/.local/share/dokoker`
   - macOS: `~/Library/Application Support/dokoker`
   - Windows: `%LocalAppData%\dokoker`

`records.json` に、docker context 名 → プロジェクト → サービス の階層で保存される
(イメージ ID はデーモンごとに異なるため context で分離)。

## 挙動のポイント・制約

- `compose down` してもプロジェクトの記録は残る。使わなくなったプロジェクトは
  `dokoker forget` で記録を消すと、そのイメージがオーファン候補になる。
- 記録の失敗はラップしたコマンドの結果に影響しない(警告を stderr に出すだけ)。
- `orphans` / `prune` は現在の docker context のみを対象にする。
- Dockerfile の `FROM` で build 時にだけ使われるベースイメージは、コンテナにも
  `config --images` にも現れないため観測できない。キャッシュとして残したい場合は
  `dokoker pin` で保護する(検出されるのはむしろ狙いどおり、という場合はそのまま)。
- `--min-age` はイメージの**作成時刻**基準docker prune の `--filter until` と同じ)。
  reproducible build のイメージは作成時刻が 1980-01-01 などに固定されるため、
  pull したてでも除外されない点に注意。

## License

MIT — see [LICENSE](LICENSE).
