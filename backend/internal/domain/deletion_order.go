package domain

//go:generate go tool go-enum --values --nocomments --sql

// DeletionOrder は、保存先プールの空き容量が閾値を下回ったときに、録画を消す順 (設計書 6.1、#3274)。
// oldest_first は古い順、watched_first は予約した人が見終えた録画を先に、それぞれを古い順に消す。
//
// ENUM(oldest_first, watched_first)
type DeletionOrder string
