# PCとモバイルのネイティブクライアントを作る

- Issue：[#1237](https://github.com/SlashNephy/kotatsu/issues/1237)（PC）、[#1262](https://github.com/SlashNephy/kotatsu/issues/1262)（モバイル）
- 関わるセクション：[設計書 7.1](../spec.v1.md#71-再生経路)

## 背景

Kotatsuの画面はブラウザとPWAで使います。PC、Android、iOS、iPadOSのそれぞれに専用のアプリを作る案がありました。

## 採らなかった案

- PC向けに、ElectronかTauriでアプリを作ります。
- AndroidとiOS、iPadOS向けに、アプリを作ります。

## 理由

- PCではブラウザで十分な性能と機能を実現できています。
- モバイルではPWAで足りています。

## 今の方法

PCでもモバイルでもブラウザかPWAで使います。

## 見直す条件

決めていません。
