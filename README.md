# win-win-ime

`Ctrl + 左Win` で日本語 IME を OFF、`Ctrl + 右Win` で ON にする Windows 常駐ツールです。
どのアプリにフォーカスがあっても効きます。

また、日本語をほとんど入力しない次の場所にフォーカスが移ると、IME を自動で OFF にします。

- Windows Terminal(WSL のシェルなど)
- Chrome のアドレスバー(マウスでクリックした場合も含む)

OFF にするのはフォーカスが移った瞬間だけなので、そのあと `Ctrl + 右Win` で ON にすれば日本語を入力できます。

## 必要なもの

- Windows 10/11 (amd64)
- ビルドする環境(WSL を想定)に Go、[Task](https://taskfile.dev/)、[go-winres](https://github.com/tc-hib/go-winres)

```sh
go install github.com/tc-hib/go-winres@latest
```

## インストール

WSL で次を実行します。

```sh
task install   # ビルドして %LOCALAPPDATA%\win-win-ime にコピーする
task start     # コピーした exe を起動する
```

`task install` と `task start` は、動いている win-win-ime を先に止めます。
コードを更新したときも、同じ 2 つを実行してください。

Windows へのログイン時に自動で起動させるには、コピーした exe を `-startup` を付けて 1 回実行します。

```powershell
& "$env:LOCALAPPDATA\win-win-ime\win-win-ime.exe" -startup
```

`-startup` と一緒に指定したオプションも登録されます(例: `-startup -prefix shift`)。
登録は毎回上書きされるので、設定を変えるときは必要なオプションをすべて付けて実行し直してください。
登録を解除するには `-uninstall` を付けて実行します。

> `-startup` は必ず `%LOCALAPPDATA%\win-win-ime` にコピーした exe から実行してください。
> WSL 側のパスの exe で登録すると、Windows の「スタートアップ アプリ」一覧にアイコンとアプリ名が表示されません。

## 使い方

| 操作 | 動作 |
| --- | --- |
| `Ctrl + 左Win` | IME を OFF |
| `Ctrl + 右Win` | IME を ON |
| Windows Terminal / Chrome のアドレスバーにフォーカス | IME を自動で OFF |

起動するとバックグラウンドで常駐し、タスクトレイに「あa」のアイコンが出ます。
アイコンの右クリックメニューでは次を選べます。

- `Show pressed keys`: 押したキー、IME の切り替え、フォーカスの移動をログウィンドウに表示します。
  ログウィンドウを閉じるとログ表示が止まります(win-win-ime は動き続けます)。
- `Exit`: win-win-ime を終了します。

アイコンが見当たらないときは、タスクバー右下の `^` の中を探してください。

## オプション

`task start -- -prefix shift` のように、`--` の後に付けて指定します。

| オプション | 内容 |
| --- | --- |
| `-prefix shift\|ctrl\|alt` | ホットキーの修飾キー(既定: `ctrl`) |
| `-auto-off=false` | フォーカスによる自動 OFF を無効にする |
| `-pass-through` | ホットキーのキー入力を他のアプリにも渡す(既定では握りつぶし、スタートメニューが開くのを防ぐ) |
| `-debug` | ログを起動元のターミナルに出す(バックグラウンドへは回らない) |
| `-foreground` | バックグラウンドへ回らず、起動元のターミナルで動かす |
| `-startup` | Windows ログイン時の自動起動に登録する |
| `-uninstall` | 自動起動の登録を解除して終了する |

## 注意

- キーボードフックはキーロガーと同じ仕組みなので、ウイルス対策ソフトが警告することがあります。
- 管理者権限で動いているアプリには、win-win-ime も管理者権限で動かさないとホットキーが効きません。
- Chrome のアドレスバーは、表示言語が日本語か英語のときだけ判定できます。
- `-startup` / `-uninstall` が変更するのは、現在のユーザーのレジストリ(`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`)だけです。

## 開発

```sh
task          # fmt -> vet -> test -> build
task test     # OS に依存しないロジックのテスト(Linux でも実行できる)
task build    # win-win-ime.exe を生成する
task clean    # 生成物を削除する
```

実装の詳細は [AGENTS.md](AGENTS.md) を参照してください。
