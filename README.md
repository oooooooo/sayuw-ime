# keywatch

Windows 上でグローバルなキーボードフックを張り、押したキーをコンソールに
ログ出力する CLI ツールです。低レベルフック (`WH_KEYBOARD_LL`) を使うため、
Chrome にフォーカスがあっても、WSL の vim を動かしている Windows Terminal
にフォーカスがあっても、同じように拾えます。

## 動作要件

- Windows 10/11 (amd64)
- ビルドには Go 1.21 以降（WSL / Linux / macOS からのクロスコンパイルで OK）

## ビルド

[Task](https://taskfile.dev/) を使います。

```sh
task build
```

`keywatch.exe` が生成されます。WSL から Windows のファイルシステムへコピーして実行してください。

```sh
cp keywatch.exe /mnt/c/Users/<you>/Desktop/
```

## 実行

Windows 側の PowerShell / コマンドプロンプトから:

```powershell
.\keywatch.exe
```

押したキーが `A`, `Ctrl+C`, `Alt+Shift+F5` のようにコンソールへ出力されます。
終了するには、そのコンソールウィンドウで `Ctrl+C` を押すか、ウィンドウを閉じてください。

## 注意点

- グローバルキーボードフックはキーロガーと同じ技術です。ウイルス対策ソフトが
  警告を出すことがあります（想定どおりの動作です）。自分の PC でのみ、
  自分が同意した用途（デモ録画・デバッグなど）で使ってください。
- 対象アプリが管理者権限で実行されている場合、フック側も管理者権限で
  実行しないとキーを拾えません。
- キーを押している間は OS のオートリピートに従って `WM_KEYDOWN` が
  連続発火するため、長押し時はログも連続して出力されます。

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
task build    # keywatch.exe の生成
task clean    # 生成物の削除
```

## 実装メモ

- `main.go`: `//go:build windows` タグ付き。`user32.dll` / `kernel32.dll` を
  `syscall.NewLazyDLL` 経由で呼び、低レベルキーボードフックのメッセージループを
  回す。外部依存なし（標準ライブラリのみ）。
- `keys.go`: OS 非依存の純粋ロジック（キー名の lParam 組み立て、修飾キー付き
  文字列のフォーマット）。ここだけは Linux/macOS でもテスト・実行できる。
