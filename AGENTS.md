# AGENTS.md

このリポジトリで作業する AI コーディングエージェント向けの案内です。

- 設計の詳細とその理由は [docs/architecture.md](docs/architecture.md) にあります。ファイルを変更する前に、そのファイルの節を読んでください。
- README.md は利用者向けです。開発の手順(task のコマンドなど)は [docs/development.md](docs/development.md) に書いてください。
- 調査したうえで、やらないと決めた案や先送りした案(Rust への書き直し、メモリの調整など)は [docs/decisions.md](docs/decisions.md) にあります。新しい案を出す前に確認してください。

## 概要

`sayuw-ime`(左右「さゆう」+ W(in)。旧名 `win-win-ime`)は、フォーカスのあるウィンドウの日本語 IME を、2 つのホットキーで OFF / ON にする Windows の常駐ツールです。
既定では、Ctrl を押しながら左 Win を押して離すと OFF、右 Win を押して離すと ON になります。
ターミナルやブラウザーのアドレスバーにフォーカスが移ると、IME を自動で OFF にします(自動 OFF)。
UI はトレイアイコンだけです(設定画面、押したキーのログ画面、終了)。表示は日本語か英語です。
設定は `HKCU\Software\sayuw-ime` に保存し、引数の `-prefix` / `-off-key` / `-on-key` / `-auto-off` で、その回だけ上書きできます。
ビルドとテストは WSL から行い、動くのは Windows(amd64)だけです。

## コマンド

```sh
task           # fmt -> vet -> lint -> test -> build
task test      # go test ./...(OS に依存しないロジック。どこでも動く)
task vet       # GOOS=windows で go vet(-unsafeptr=false)
task lint      # GOOS=windows で golangci-lint(すべての linter。.golangci.yml)
task smoke     # Windows 専用のテストを、WSL インタロップでこの PC で実行(下記)
task build     # sayuw-ime.exe を作る(PATH の通った go-winres が必要)
task deploy    # install + start。コードを変えたらこれを実行する
task install   # ビルドし、動いている sayuw-ime を止め、%LOCALAPPDATA%\sayuw-ime にコピー
task start     # コピーした exe を(起動し直して)起動。引数は -- の後に
```

`task smoke` は、設定画面とログ画面を画面の外に開き、少しの間フックを入れ、画像を `smoke-out/` に保存します。

## 規約

- **Windows で確かめる。** ビルドタグ付きの(Windows 専用の)コードを変えたら、`task smoke` を実行する。
  GUI を変えたら、`smoke-out/settings-ja.png` と `settings-en.png` も見る。ラベルの幅の検査は、両方の言語で通ること。
- **バグを直すときは、失敗するテストから書く。** テストは、近道をせず、利用者と同じ経路を通すこと(例: 画面の入力欄の文字列を解析 → 保存 → 読み込み)。直す前に、そのテストが失敗することを確かめる。
- **利用者が頼りにしている動作を変える前に、確認する。** ホットキーの判定、引数、既存の設定とその既定値、何をどこに保存するかが対象で、先に選択肢を示すこと。
  既定でオフの新しい機能を足すだけなら確認は不要だが、依頼で決まっていない点(既定値、既存の利用者にどう届けるか)は確認する。
- **実際のアプリでしかわからない値は、推測しない。** ブラウザーのアドレスバーのアクセシビリティ上の名前などは、`押したキーを表示` の `[focus]` の行を利用者に貼ってもらう。
- **利用者から見える変更は、同じ変更で README.md も直す**(設定の表、引数、アンインストールの手順など)。
- **コミットの前に `task lint` を通す。** 指摘は直すのが基本。
  linter を無効にしたり `//nolint` を書いたりするのは、このコードの性質に合わない規則だけにして、理由を必ず書く(`.golangci.yml` のコメント、`//nolint:<linter> // 理由`)。
- **1 つのコミットには 1 つの目的だけ**を入れ、本文に理由を書く。
- **レビューでは、脅威の前提を明示する。** 個人の PC で本人だけが使うツールで、同じユーザーの権限で動くマルウェアは対象外(そもそもツールを終了させたり差し替えたりできる)。
  指摘は、「確定したバグ(再現手順かコードの根拠付き)」「念のための強化」「問題ではない」に分類する。
- **言語:** README と docs は日本語で書く。コードのコメント、コミットメッセージ、ログ、コマンドラインの出力は英語。
  GUI の文言は、`uiTextJA` と `uiTextEN`(`ui_text.go`)の両方に入れる。

## 破りやすい制約

- **フックのスレッド(`hook.go`)で、待たされる可能性のある処理をしない。** セッション内のすべてのキー入力がフックの処理を待ち、Windows は遅いフックを黙って外す。
  他のアプリとやり取りする処理は、すべてメインスレッドで行う。
- **ウィンドウはスレッドに属する。** ウィンドウは、メインスレッドで作って使う(テストでは、固定した 1 つの OS スレッドで)。
- **Win32 と COM の構造体の配置は、x64 が前提**(`unsupported_arch.go` がそれ以外のビルドを止める)。
  COM に `uintptr` で渡すポインタは、必ず `comCall`(`//go:uintptrescapes`)を通す。
- **ログイン時の自動起動は、`%LOCALAPPDATA%\sayuw-ime` にコピーした exe からだけ登録する。** WSL のビルド用のフォルダーから登録しない。
- **保存済みの設定は、既定値より優先される。** 設定画面で一度保存すると、保存したルールの一覧がそのまま使われる。
  そのため、`defaultAutoOffRules` に追加した項目は、一度も保存していない利用者にしか届かない。そのことを書くか、`savedSettings.Version` を使った移行処理を加えること。
  また、古い JSON にない項目はゼロ値になるので、既定値が true の真偽値は、`savedSettings` ではポインタにすること(`AutoOff` と同じ)。
- **設定を 1 つ足すときに触る箇所は、次のすべて:**
  - `settings` と `defaultSettings`
  - `savedSettings`、`marshalSettings`、`unmarshalSettings`
  - `applySettings` / `currentSettings` と、それらが設定する実行中の状態
  - 設定画面(`addSettingsControls`、`settingsFromWindow`、新しいコントロールより下の配置と `settingsClientH`)
  - 両方の `uiText`
  - README の設定の表
  - `smoke_windows_test.go` のコントロールの ID の一覧と、往復テストの例
- **バージョンは 2 か所に書く。** `sayuw-ime.go` の `version` 定数と、`winres/winres.json`(exe のバージョン情報)。上げるときは両方を変える(`TestVersionMatchesWinres` が一致を確かめる)。
- 純粋なロジック(解析、判定、整形)は、`task test` が Linux でもテストできるように、`sayuw-ime.go` に置く。

## ファイル

| ファイル | 内容 |
| --- | --- |
| `main.go` | 引数、バックグラウンドでの起動し直し、多重起動の防止、Run キー |
| `hook.go` | 専用スレッドで動く、低レベルのキーボード / マウスフック |
| `ime.go` | 他のアプリの IME の ON / OFF |
| `focus.go` | フォーカスの WinEvent(自動 OFF、管理者権限のアプリの通知、フォーカスのログ) |
| `settings.go` | 設定のレジストリへの保存と読み込み |
| `settingswindow.go` | 設定画面 |
| `tray.go` | トレイアイコン、メニュー、バルーン、メッセージ用の非表示のウィンドウ |
| `logwindow.go` | 押したキーのログ画面と `logLine` |
| `uninstall.go` | 設定画面の `アンインストール...`(自動起動の登録、設定、インストール先のフォルダーの削除) |
| `ui_text.go` | GUI の文言(日本語と英語) |
| `sayuw-ime.go` | OS に依存しないロジック(ホットキーの状態機械、ルール、設定) |
| `sayuw-ime_test.go` | `task test` のテスト |
| `smoke_windows_test.go` | `task smoke` のテスト |
| `winres/` | アイコンとバージョン情報(go-winres で exe に埋め込む) |
