# win-win-ime

Windows 上でグローバルなキーボードフックを張り、押したキーをコンソールに
ログ出力する CLI ツールです。低レベルフック (`WH_KEYBOARD_LL`) を使うため、
Chrome にフォーカスがあっても、WSL の vim を動かしている Windows Terminal
にフォーカスがあっても、同じように拾えます。

## 機能

- 押したキーを `A`, `Ctrl+C`, `Alt+Shift+F5` のようにコンソールへログ出力
- `Shift + 左Windowsキー` で日本語 IME を OFF、`Shift + 右Windowsキー` で
  ON にするグローバルホットキー。既定ではこのキー入力は他アプリ・OS には
  伝播しません（Windows キー単体によるスタートメニュー起動などの誤動作を
  防ぐため）。他アプリにも通常通り伝播させたい場合は `-pass-through`
  オプションを付けて起動してください。

## 動作要件

- Windows 10/11 (amd64)
- ビルドには Go 1.21 以降（WSL / Linux / macOS からのクロスコンパイルで OK）

## ビルド

[Task](https://taskfile.dev/) を使います。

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

押したキーが `A`, `Ctrl+C`, `Alt+Shift+F5` のようにコンソールへ出力されます。
終了するには、そのコンソールウィンドウで `Ctrl+C` を押すか、ウィンドウを閉じてください。

`Shift + 左Win` / `Shift + 右Win` を押すと、フォーカスのあるウィンドウの
日本語 IME が OFF / ON に切り替わり、`[win-win-ime] IME OFF` / `[win-win-ime] IME ON`
がログに出力されます。

```powershell
.\win-win-ime.exe -pass-through
```

`-pass-through` を付けると、上記ホットキーのキー入力を他アプリ・OS にも
通常通り伝播させます（既定ではブロックされます）。

## 注意点

- グローバルキーボードフックはキーロガーと同じ技術です。ウイルス対策ソフトが
  警告を出すことがあります（想定どおりの動作です）。自分の PC でのみ、
  自分が同意した用途（デモ録画・デバッグなど）で使ってください。
- 対象アプリが管理者権限で実行されている場合、フック側も管理者権限で
  実行しないとキーを拾えません。
- キーを押している間は OS のオートリピートに従って `WM_KEYDOWN` が
  連続発火するため、長押し時はログも連続して出力されます。
- IME 切り替えはフォーカスのあるウィンドウの IME ウィンドウに
  `WM_IME_CONTROL` を送る方式です。IME に対応しないアプリでは何も
  起きない場合があります。
- `Shift + 左Win` / `Shift + 右Win` は既定でこの win-win-ime がキー入力を
  握りつぶすため、他アプリやスタートメニューには渡りません。通常通り
  渡したい場合は `-pass-through` を使ってください。

## テスト

Windows 依存部分（`syscall` 経由の Win32 API 呼び出し）を除いた純粋ロジック
（`keys.go`）はどの OS からでもテストできます。

```sh
task test
```

## 開発タスク

```sh
task          # fmt -> vet -> test -> build を通しで実行
task fmt      # gofmt
task vet      # GOOS=windows での go vet
task test     # go test ./...
task build    # win-win-ime.exe の生成
task clean    # 生成物の削除
```

## 実装メモ

- `main.go`: `//go:build windows` タグ付き。`user32.dll` / `kernel32.dll` /
  `imm32.dll` を `syscall.NewLazyDLL` 経由で呼び、低レベルキーボードフックの
  メッセージループを回す。IME 切り替えは `ImmGetDefaultIMEWnd` +
  `WM_IME_CONTROL` でフォーカス中のウィンドウに対して行う。外部依存なし
  （標準ライブラリのみ）。`-pass-through` フラグは `flag` パッケージで処理。
- `keys.go`: OS 非依存の純粋ロジック（キー名の lParam 組み立て、修飾キー付き
  文字列のフォーマット、IME ホットキー判定 `imeHotkeyAction` とログ整形
  `formatIMEActionLog`、VK コード定数）。ここだけは Linux/macOS でも
  テスト・実行できる。
