# sayuw-ime

`Ctrl + 左Win` で日本語 IME を OFF、`Ctrl + 右Win` で ON にする Windows 常駐ツールです。
どのアプリにフォーカスがあっても効きます。

また、日本語をほとんど入力しない次の場所にフォーカスが移ると、IME を自動で OFF にします。

- Windows Terminal(WSL のシェルなど)
- Chrome のアドレスバー(マウスでクリックした場合も含む)

OFF にするのはフォーカスが移った瞬間だけなので、そのあと `Ctrl + 右Win` で ON にすれば日本語を入力できます。

名前は「左右(さゆう)の W(Win キー)」から来ています。

## 必要なもの

- Windows 10/11 (amd64)
- ビルドする環境(WSL を想定)に Go、[Task](https://taskfile.dev/)、[go-winres](https://github.com/tc-hib/go-winres)

```sh
go install github.com/tc-hib/go-winres@latest
```

## インストール

WSL で次を実行します。

```sh
task install   # ビルドして %LOCALAPPDATA%\sayuw-ime にコピーする
task start     # コピーした exe を起動する
```

`task install` と `task start` は、動いている sayuw-ime を先に止めます。
コードを更新したときも、同じ 2 つを実行してください。

Windows へのログイン時に自動で起動させるには、トレイアイコンの右クリックメニューの `Settings...` で
`Start at Windows login` をオンにします。

> 自動起動の登録は、`%LOCALAPPDATA%\sayuw-ime` にコピーした exe(`task start` で起動したもの)で行ってください。
> WSL 側のパスの exe で登録すると、Windows の「スタートアップ アプリ」一覧にアイコンとアプリ名が表示されません。

### win-win-ime からの移行

旧名 win-win-ime で使っていた場合は、インストールの前に PowerShell で旧版を止め、自動起動の登録と設定を消してください。

```powershell
taskkill /F /IM win-win-ime.exe
& "$env:LOCALAPPDATA\win-win-ime\win-win-ime.exe" -uninstall
Remove-Item -Recurse "$env:LOCALAPPDATA\win-win-ime"
Remove-Item -Recurse "HKCU:\Software\win-win-ime" -ErrorAction SilentlyContinue
```

設定は引き継がれないので、新しい版の `Settings...` で設定し直してください。

## 使い方

| 操作 | 動作 |
| --- | --- |
| `Ctrl + 左Win` | IME を OFF |
| `Ctrl + 右Win` | IME を ON |
| Windows Terminal / Chrome のアドレスバーにフォーカス | IME を自動で OFF |

起動するとバックグラウンドで常駐し、タスクトレイに「あa」のアイコンが出ます。
アイコンの右クリックメニューでは次を選べます。

- `Settings...`: 設定画面を開きます(下記)。
- `Show pressed keys`: 押したキー、IME の切り替え、フォーカスの移動をログウィンドウに表示します。
  ログウィンドウを閉じるとログ表示が止まります(sayuw-ime は動き続けます)。
- `Exit`: sayuw-ime を終了します。

アイコンが見当たらないときは、タスクバー右下の `^` の中を探してください。

## 設定

`Settings...` で次を設定できます。`OK` を押すとすぐに反映され、次回以降の起動にも引き継がれます。

| 項目 | 内容 |
| --- | --- |
| Hotkey modifier | ホットキーの修飾キー: `Ctrl`(既定) / `Shift` / `Alt` |
| Turn the IME off when focusing ... | フォーカスによる自動 OFF(既定: オン) |
| Start at Windows login | Windows ログイン時に自動で起動する |

## コマンドライン引数

`task start -- -prefix shift` のように、`--` の後に付けて指定します。

| 引数 | 内容 |
| --- | --- |
| `-prefix shift\|ctrl\|alt` / `-auto-off=false` | 設定の同じ項目を、その回だけ上書きする |
| `-pass-through` | ホットキーの Win キーの入力を他のアプリにも渡す(既定では握りつぶし、スタートメニューが開くのを防ぐ) |
| `-debug` | ログを起動元のターミナルに出す(バックグラウンドへは回らない) |
| `-foreground` | バックグラウンドへ回らず、起動元のターミナルで動かす |
| `-startup` | Windows ログイン時の自動起動に登録する |
| `-uninstall` | 自動起動の登録を解除して終了する |

## 注意

- キーボードフックはキーロガーと同じ仕組みなので、ウイルス対策ソフトが警告することがあります。
- 管理者権限で動いているアプリには、sayuw-ime も管理者権限で動かさないとホットキーが効きません。
- Chrome のアドレスバーは、表示言語が日本語か英語のときだけ判定できます。
- 設定と自動起動の登録は、現在のユーザーのレジストリ(`HKCU\Software\sayuw-ime` と `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`)に保存します。

## 開発

```sh
task          # fmt -> vet -> test -> build
task test     # OS に依存しないロジックのテスト(Linux でも実行できる)
task build    # sayuw-ime.exe を生成する
task clean    # 生成物を削除する
```

実装の詳細は [AGENTS.md](AGENTS.md) を参照してください。
