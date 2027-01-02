# QSVEnc、NVEnc、VCEEncでエンコードする

- Issue：[#1577](https://github.com/SlashNephy/kotatsu/issues/1577)
- 関わるセクション：[設計書 7.3](../spec.v1.md#73-kyusu-によるトランスコード)、[設計書 6.1](../spec.v1.md#61-後処理のジョブ)

## 背景

kyusuと録画の変換はFFmpegでエンコードします。GPUでのエンコードに特化したツール（rigaya氏のQSVEnc、NVEnc、VCEEnc）を使う案がありました。

## 採らなかった案

FFmpegと並べて選べるエンコーダーとして、この3つを足します。

## 理由

- QSVEncは、同じGPUで動くFFmpegの`h264_qsv`より画質が下がりました。
- NVEncはCUDAを使う経路の画質で見送りました。
- QSVEncとNVEncでは、Iフレームの位置をフレームの数でしか指定できません。録画の仮想HLSは、決まった秒数ごとにセグメントが始まることを前提にしているので、キーフレームがそろいません。
- VCEEncは、動かせるGPUがなかったため、計測していません。

計測の方法と結果はIssueのコメントにあります。

## 今の方法

FFmpegのx264、VAAPI、QSV、NVENCから選びます。

## 見直す条件

決めていません。
