# dokoker

[English](README.md) | 日本語

**どこで使っているか分からない Docker イメージを、推測せずに整理する。**

`dokoker` は `docker compose` のラッパーです。Compose
プロジェクトごとに使ったイメージを記録し、Docker
が把握しているコンテナの情報と突き合わせます。どこからも参照されていないイメージを確認してから、安全に削除できます。

名前は Docker と「どこかー」のもじり。「あのイメージ、どこかーで使ってたっけ？」
という場面のためのツールです。

## クイックスタート

### 1. インストール

`docker`、`docker compose`、`docker context` が必要です。

[Releases](https://github.com/yukitaka/dokoker/releases)
からバイナリを取得するか、Go でインストールします。

```sh
go install github.com/yukitaka/dokoker@latest
```

Nix では flake をそのまま実行またはインストールできます。

```sh
nix run github:yukitaka/dokoker -- orphans
nix profile install github:yukitaka/dokoker
```

現在のソースからビルドする場合:

```sh
go build -o dokoker .
```

### 2. `docker compose` の代わりに使う

```sh
dokoker compose up -d
```

`compose` より後の引数は、`-f`、`-p`、profile
を含めてそのまま渡されます。終了コードも元のコマンドと同じです。

```sh
dokoker compose -f compose.yml -f compose.gpu.yml --profile gpu up -d
```

`up`、`create`、`start`、`restart`、`run`、`build`、`pull`
が成功すると、そのプロジェクトのイメージ参照が自動で更新されます。

### 3. イメージを確認する

対話形式で確認するなら:

```sh
dokoker tui
```

全イメージの状態と、残すべき根拠を表示します。`a`
でオーファンをまとめて選び、`d` で対象を確認してから削除できます。

通常のコマンドで確認する場合:

```sh
dokoker images                  # 全イメージと状態
dokoker orphans                 # 削除候補だけ
dokoker orphans --min-age 24h   # 作成直後のイメージを除外
dokoker prune                   # 対象を確認して削除
```

`images` と `orphans` は何も削除しません。`prune`
は削除前に確認します。意図的に確認を省略するときだけ `-f` を使ってください。

## 最初に削除する前に

Dokoker は Compose
の構成、ビルドしたタグ、コンテナを観測できます。一方、Dockerfile の `FROM`
のようにビルド中だけ使われるイメージは観測できません。ビルドキャッシュなど、残したいイメージは
pin で保護します。

```sh
dokoker pin golang:1.26
dokoker unpin golang:1.26
```

`compose down`
の後も記録は残るため、一時停止中のプロジェクトは保護されます。今後使わないプロジェクトは、明示的に記録を削除します。

```sh
dokoker forget my-project
```

そのプロジェクトのイメージは、ほかに参照がなければオーファン候補になります。

## よくある使い方

### Compose の外でビルドする

テスト用や push 用に作ったイメージをオーファンと誤判定させないため、build
ラッパーを使います。

```sh
dokoker build -t myapp:latest .
dokoker buildx build -t registry.example.com/myapp:latest --push .
```

各 `-t` / `--tag` と、生成された image ID
が記録されます。タグが新しいイメージを指すか削除されると、古いイメージはオーファンになり得ます。

### TUI を使う

| キー      | 操作                           |
| --------- | ------------------------------ |
| `↑` / `↓` | 移動                           |
| `space`   | 選択・解除                     |
| `a`       | 全オーファンを選択             |
| `n`       | 選択をすべて解除               |
| `o`       | オーファンだけ表示             |
| `p`       | 現在のイメージを pin / unpin   |
| `d`       | 選択したイメージを確認して削除 |
| `r`       | 再読み込み                     |
| `q`       | 終了                           |

削除には必ず、対象の選択と確認が必要です。

### スクリプト・エージェントから使う

参照系コマンドは `--json` に対応しています。`images --json` は TUI
と同じイメージ情報と参照根拠を、端末なしで返します。

```sh
dokoker images --json
dokoker orphans --json
dokoker refs --json
dokoker prune -f --json
```

すべての JSON 出力に `"schema_version": 1` と対象の Docker `"context"`
が入ります。配列は常に配列として返り、安定した順序にソートされます。フィールド追加ではバージョンを維持し、非互換な変更で更新します。イメージの参照根拠
`evidence[].kind` は `container`、`service`、`config`、`build`、`pin`
のいずれかです。

CI では `--exit-code` により、オーファンの検出とエラーを区別できます。

```sh
dokoker orphans -q --exit-code
# 0: なし、3: オーファンあり、1: 実行時エラー、2: 使い方の誤り
```

stdin が端末でない場合、`prune` には `-f` が必要です。確認メッセージを JSON
に混ぜないため、`prune --json` にも `-f` が必要です。

コーディングエージェントに dokoker 専用の操作手順を渡す場合:

```sh
dokoker skill --install
```

`.claude/skills/dokoker/SKILL.md` に書き出します。出力先は `--dir`
で変更でき、既存ファイルは `--force` で上書きできます。

## コマンド一覧

| コマンド                                                     | 用途                                           |
| ------------------------------------------------------------ | ---------------------------------------------- |
| `dokoker compose [ARGS...]`                                  | Docker Compose を実行し、イメージ参照を記録    |
| `dokoker build [ARGS...]`                                    | `docker build` を実行し、タグ付きの出力を記録  |
| `dokoker buildx [ARGS...]`                                   | `docker buildx` を実行し、タグ付きの出力を記録 |
| `dokoker tui`                                                | イメージの確認・pin・削除を対話形式で操作      |
| `dokoker images [--json]`                                    | 全イメージの状態と参照根拠を表示               |
| `dokoker refs [--json]`                                      | プロジェクトからイメージへの参照記録を表示     |
| `dokoker orphans [-q\|--json] [--min-age DUR] [--exit-code]` | オーファンを表示                               |
| `dokoker prune [-f] [--json] [--min-age DUR]`                | オーファンを削除                               |
| `dokoker pin IMAGE...`                                       | 自動観測できないイメージを保護                 |
| `dokoker unpin IMAGE...`                                     | 保護を解除                                     |
| `dokoker forget PROJECT`                                     | 1プロジェクト分の記録を削除                    |
| `dokoker skill [--install]`                                  | エージェント向けスキルを表示またはインストール |

組み込みのヘルプ全体は `dokoker help` で確認できます。

## オーファンの判定方法

Dokoker は複数の参照根拠を記録します。

| 参照根拠                         | 取得元                                            | 照合方法             |
| -------------------------------- | ------------------------------------------------- | -------------------- |
| サービスが実際に使ったイメージ   | プロジェクトのコンテナを `docker inspect`         | image ID             |
| プロジェクトで宣言されたイメージ | 全 profile を有効にした `compose config --images` | 正規化したイメージ名 |
| Compose の外でビルドしたイメージ | `dokoker build` / `dokoker buildx` に渡したタグ   | image ID             |
| 明示的な例外                     | `dokoker pin`                                     | 名前または ID        |

次の条件をすべて満たしたときだけ、オーファンと判定します。

```text
image ID が記録されていない
AND どの repository:tag も記録名に一致しない
AND 停止中を含む、どのコンテナにも使われていない
AND pin されていない
```

サービスの観測結果は、そのサービスを次に起動したときに置き換わります。そのため、リビルドで古くなったイメージはオーファンになれます。Compose
の構成は `-f`
の組み合わせごとに保存するため、別々のタイミングで使った構成も、プロジェクトを忘れるまでは保護されます。イメージ名は
`:latest` の補完と `docker.io/library/` の除去を行って照合します。

参照の記録に失敗した場合は警告を表示しますが、ラップした Docker
コマンドの実行結果は変更しません。

## データと Docker context

image ID は Docker daemon ごとに異なるため、記録は Docker context
別に管理します。`images`、`orphans`、`prune` は現在の context
だけを対象にします。

`records.json` は、次のうち最初に該当する場所へ保存されます。

1. `$DOKOKER_DATA_DIR`
2. `$XDG_DATA_HOME/dokoker`
3. OS ごとの標準データディレクトリ:
   - Linux: `~/.local/share/dokoker`
   - macOS: `~/Library/Application Support/dokoker`
   - Windows: `%LocalAppData%\dokoker`

`--min-age` は、Docker の `--filter until`
と同様にイメージの作成時刻を使います。reproducible build
では作成時刻が意図的に古く設定されることがあるため、pull
したばかりのイメージが除外されるとは限りません。確実に保護する場合は `pin`
を使ってください。

## ライセンス

MIT — [LICENSE](LICENSE) を参照してください。
