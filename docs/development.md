# 開発

sayuw-ime を開発する人向けの手順です。使い方は [README](../README.md) を参照してください。

開発の規約は [AGENTS.md](../AGENTS.md)、設計の詳細は [architecture.md](architecture.md)、
やらないと決めたことは [decisions.md](decisions.md) にあります。

## 必要なもの

README の「必要なもの」と同じです(WSL、Go、Task、go-winres)。
`task lint` には、WSL の中に [golangci-lint](https://golangci-lint.run/) も必要です。

## コマンド

```sh
task          # fmt -> vet -> lint -> test -> build
task test     # OS に依存しないロジックのテスト(Linux でも実行できる)
task vet      # GOOS=windows で go vet
task lint     # golangci-lint(すべての linter を有効にした設定。.golangci.yml)
task smoke    # Windows 上でのテスト(WSL から実行。画面の外でウィンドウを開き、画像を smoke-out/ に保存)
task build    # sayuw-ime.exe を生成する
task deploy   # install + start
task install  # ビルドし、動いている sayuw-ime を止め、%LOCALAPPDATA%\sayuw-ime にコピーする
task start    # コピーした exe を(動いていれば止めてから)起動する
task clean    # 生成物を削除する
```

`task deploy` / `task install` / `task start` は、WSL から Windows を操作する前提です。
WSL のない Windows では使えません。

## 引数を付けて起動する

`task start -- -prefix shift` のように、`--` の後に引数を付けます。
`task deploy -- -prefix shift` のように、`task deploy` にも付けられます。
どちらも、動いている sayuw-ime をいったん止めてから起動します。
引数の一覧は、README の「コマンドライン引数」にあります。
