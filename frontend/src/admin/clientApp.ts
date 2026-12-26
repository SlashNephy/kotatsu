// ClientApp は、連携のためにユーザーが登録する OAuth クライアントの、今の登録。
type ClientApp = { clientId?: string | null; configured: boolean };

// canSaveClientApp は、入力したクライアント ID とシークレットで登録を変えられるかを返す。サーバーが拒否する組み合わせでは押させない。
// クライアント ID を空にして保存すると、登録を消す。登録済みなら、シークレットを空にすると前のものを残す。
export function canSaveClientApp(app: ClientApp, clientId: string, clientSecret: string): boolean {
  const id = clientId.trim();
  if (id === '') {
    return app.configured && clientSecret === '';
  }
  if (clientSecret === '') {
    return app.configured && id !== app.clientId;
  }

  return clientSecret.trim() !== '';
}
