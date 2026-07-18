# win-win-ime

Windows 上でグローバルなキーボードフックを張り、`Shift + 左Windowsキー` /
`Shift + 右Windowsキー` で日本語 IME を OFF / ON に切り替える CLI ツールです。
低レベルフック (`WH_KEYBOARD_LL`) を使うため、Chrome にフォーカスがあっても、
WSL の vim を動かしている Windows Terminal にフォーカスがあっても、同じように
効きます。

## 機能

- `Shift + 左Windowsキー` で日本語 IME を OFF、`Shift + 右Windowsキー` で
  ON にするグローバルホットキー。既定ではこのキー入力は他アプリ・OS には
  伝播しません（Windows キー単体によるスタートメニュー起動などの誤動作を
  防ぐため）。他アプリにも通常通り伝播させたい場合は `-pass-through`
  オプションを付けて起動してください。
- 既定では何もログ出力しません（Windows 起動時に常駐させる用途を想定した
  静音動作）。`-debug` を付けると、押したキー(`A`, `Ctrl+C`,
  `Alt+Shift+F5` など)と IME ホットキーの発火をコンソールへログ出力します。
- `-startup` オプションで、Windows ログイン時にこのツールが自動起動する
  ように登録できます。`-uninstall` オプションで登録を解除できます。
- 実行ファイルにアイコンとバージョン情報(製品名 "Win-Win IME" など)を
  埋め込んでいるため、Windows の「設定 > アプリ > スタートアップ」や
  タスクマネージャーのスタートアップ タブに、レジストリパスではなく
  アイコンと製品名で表示されます。

## 動作要件

- Windows 10/11 (amd64)
- ビルドには Go 1.21 以降（WSL / Linux / macOS からのクロスコンパイルで OK）

## ビルド

[Task](https://taskfile.dev/) を使います。アイコン・バージョン情報の埋め込みに
[go-winres](https://github.com/tc-hib/go-winres) を使うため、事前にインストールしてください。

```sh
go install github.com/tc-hib/go-winres@latest
```

```sh
task build
```

`win-win-ime.exe` が生成されます。WSL から Windows のファイルシステムへコピーして実行してください。

```sh
cp win-win-ime.exe /mnt/c/Users/<you>/Desktop/
```

## 実行

Windows 側の PowerShell / コマンドプロンプトから:

```powershell
.\win-win-ime.exe
```

既定では何もコンソール出力しません。`Shift + 左Win` / `Shift + 右Win` を
押すと、フォーカスのあるウィンドウの日本語 IME が OFF / ON に切り替わります。
終了するには、そのコンソールウィンドウで `Ctrl+C` を押すか、ウィンドウを
閉じてください。

```powershell
.\win-win-ime.exe -debug
```

`-debug` を付けると、押したキー(`A`, `Ctrl+C`, `Alt+Shift+F5` など)と
`[win-win-ime] IME OFF` / `[win-win-ime] IME ON` のホットキー発火ログが
コンソールに出力されます。

```powershell
.\win-win-ime.exe -pass-through
```

`-pass-through` を付けると、IME ホットキーのキー入力を他アプリ・OS にも
通常通り伝播させます（既定ではブロックされます）。

```powershell
.\win-win-ime.exe -startup
```

`-startup` を付けて一度実行すると、`HKEY_CURRENT_USER\Software\Microsoft\
Windows\CurrentVersion\Run` にこの実行ファイルのパスを登録し(管理者権限は
不要)、そのまま監視を開始します。以降は Windows へのログインのたびに
`win-win-ime.exe` が自動起動します。

```powershell
.\win-win-ime.exe -uninstall
```

`-uninstall` を付けて実行すると、`-startup` で登録したレジストリの値を
削除して終了します(監視は開始しません)。未登録の場合は何もせず終了します。

`-debug` / `-pass-through` / `-startup` は組み合わせて指定できます
(例: `.\win-win-ime.exe -startup -debug`)。`-uninstall` は他のオプションと
組み合わせても常に削除のみ行って終了します。

## 注意点

- グローバルキーボードフックはキーロガーと同じ技術です。ウイルス対策ソフトが
  警告を出すことがあります（想定どおりの動作です）。自分の PC でのみ、
  自分が同意した用途（デモ録画・デバッグなど）で使ってください。
- 対象アプリが管理者権限で実行されている場合、フック側も管理者権限で
  実行しないとキーを拾えません。
- `-debug` 指定時、キーを押している間は OS のオートリピートに従って
  `WM_KEYDOWN` が連続発火するため、長押し時はログも連続して出力されます。
- IME 切り替えはフォーカスのあるウィンドウの IME ウィンドウに
  `WM_IME_CONTROL` を送る方式です。IME に対応しないアプリでは何も
  起きない場合があります。
- `Shift + 左Win` / `Shift + 右Win` は既定でこの win-win-ime がキー入力を
  握りつぶすため、他アプリやスタートメニューには渡りません。通常通り
  渡したい場合は `-pass-through` を使ってください。
- `-startup` / `-uninstall` は現在のユーザーの `HKCU` レジストリのみを
  変更します。管理者権限は不要です。

## テスト

Windows 依存部分（`syscall` 経由の Win32 API 呼び出し）を除いた純粋ロジック
（`win-win-ime.go`）はどの OS からでもテストできます。

```sh
task test
```

## 開発タスク

```sh
task          # fmt -> vet -> test -> build を通しで実行
task fmt      # gofmt
task vet      # GOOS=windows での go vet
task test     # go test ./...
task winres   # winres/ からアイコン・バージョン情報の .syso を生成(build の依存タスク)
task build    # win-win-ime.exe の生成
task clean    # 生成物の削除
```

## 実装メモ

- `main.go`: `//go:build windows` タグ付き。`user32.dll` / `kernel32.dll` /
  `imm32.dll` / `advapi32.dll` を `syscall.NewLazyDLL` 経由で呼び、低レベル
  キーボードフックのメッセージループを回す。IME 切り替えは
  `ImmGetDefaultIMEWnd` + `WM_IME_CONTROL` でフォーカス中のウィンドウに
  対して行う。`-startup` は `RegCreateKeyExW` / `RegSetValueExW` で
  `HKCU\...\Run` に自身の実行ファイルパスを書き込み(`registerStartup`)、
  `-uninstall` は `RegDeleteKeyValueW` でその値を削除する
  (`unregisterStartup`)。外部依存なし（標準ライブラリのみ）。
  `-pass-through` / `-debug` / `-startup` / `-uninstall` フラグは `flag`
  パッケージで処理。
- `win-win-ime.go`: OS 非依存の純粋ロジック（キー名の lParam 組み立て、
  修飾キー付き文字列のフォーマット、IME ホットキー判定 `imeHotkeyAction`
  とログ整形 `formatIMEActionLog`、VK コード定数）。ここだけは Linux/macOS
  でもテスト・実行できる。
- `winres/winres.json` + `winres/icon-*.png`: [go-winres](https://github.com/tc-hib/go-winres)
  用の設定とアイコン画像(トグルスイッチをモチーフにしたもの)。`task winres`
  が読み込み、アイコンと製品名などのバージョン情報を含む
  `rsrc_windows_amd64.syso` を生成する。この `.syso` は `go build` 実行時に
  自動的にリンクされ、`-startup` で登録した際に Windows の設定・タスク
  マネージャーのスタートアップ一覧でアイコン・製品名が表示されるようになる
  (でないとレジストリパスがそのまま表示される)。生成物なのでコミットしない
  (`.gitignore` 対象)。
