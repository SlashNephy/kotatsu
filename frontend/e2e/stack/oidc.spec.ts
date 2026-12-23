// モックの OIDC の IdP (backend/internal/cmd/fakeidp) で、OIDC のログインを通しで確認する (#1525、設計書 9.4、9.5、docs/testing.md)。
// scripts/e2e-stack.sh から流す。初回セットアップの管理者 (flows.spec.ts) がいる前提なので、stack の後に流す。
//
// ログインのボタンからの流れはブラウザで、拒否する場面は、素の HTTP のクライアントで確認する。ログインの流れでは、
// 何を送って何が返ったかが仕様そのものなので、リダイレクトを追わずに、そのまま確認する。
// Playwright の request は資格情報を自動で足すので、拒否する場面には使わない。
import { readFileSync } from 'node:fs';

import { expect, test } from '@playwright/test';

import { totp } from './totp';

const baseURL = process.env['KOTATSU_E2E_URL'] ?? '';
const controlURL = process.env['KOTATSU_E2E_IDP_CONTROL_URL'] ?? '';
// 初回セットアップで作った管理者のユーザー名 (flows.spec.ts)。自動で作るユーザーと重なる場面に使う。
const localAdminUsername = 'e2e-admin';

// queries は、画面のクエリの ID と本文の対応表。サーバーは、ここにある ID だけを受け付ける (設計書 9.1、#2864)。
const queries = JSON.parse(
  readFileSync(
    new URL('../../../backend/internal/web/graph/persisted/queries.json', import.meta.url),
    'utf8',
  ),
) as Record<string, string>;

// documentIdOf は、名前が operation の画面の操作の ID を返す。
function documentIdOf(operation: string): string {
  const entry = Object.entries(queries).find(([, text]) =>
    new RegExp(`^(query|mutation|subscription) ${operation}\\b`).test(text),
  );
  if (entry === undefined) {
    throw new Error(`the screen has no operation named ${operation}`);
  }

  return entry[0];
}

// Identity は、モックの IdP が次に発行する ID トークンのユーザー。
type Identity = {
  subject: string;
  username: string;
  name: string;
  groups?: string[];
  // omitGroups なら、グループの claim を載せない。
  omitGroups?: boolean;
};

async function nextIdentity(identity: Identity): Promise<void> {
  const response = await fetch(`${controlURL}/next`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ groups: [], omitGroups: false, ...identity }),
  });
  expect(response.status).toBe(204);
}

async function resetIdentity(): Promise<void> {
  const response = await fetch(`${controlURL}/reset`, { method: 'POST' });
  expect(response.status).toBe(204);
}

// Client は、Kotatsu に送る Cookie を自分で持つ、素の HTTP のクライアント。リダイレクトは追わない。
class Client {
  readonly cookies = new Map<string, string>();

  async send(path: string, init: RequestInit & { origin?: string | null } = {}): Promise<Response> {
    const headers = new Headers(init.headers);
    if (this.cookies.size > 0) {
      headers.set(
        'Cookie',
        [...this.cookies].map(([name, value]) => `${name}=${value}`).join('; '),
      );
    }
    // 状態を変える POST には、同じオリジンの Origin を付ける。origin に null を渡せば付けない。
    const origin = init.origin === undefined ? baseURL : init.origin;
    if (init.method === 'POST' && origin !== null) {
      headers.set('Origin', origin);
    }
    const response = await fetch(new URL(path, baseURL), { ...init, headers, redirect: 'manual' });
    for (const header of response.headers.getSetCookie()) {
      const [pair, ...attributes] = header.split(';');
      const name = pair!.slice(0, pair!.indexOf('=')).trim();
      const value = pair!.slice(pair!.indexOf('=') + 1).trim();
      // 空の値、Max-Age=0、過去の Expires は、Cookie を消す。
      const expired = attributes.some((attribute) => {
        const [key, raw] = attribute.split('=').map((part) => part.trim());
        return (
          (key?.toLowerCase() === 'max-age' && Number(raw) <= 0) ||
          (key?.toLowerCase() === 'expires' && Date.parse(raw ?? '') <= Date.now())
        );
      });
      if (value === '' || expired) {
        this.cookies.delete(name);
      } else {
        this.cookies.set(name, value);
      }
    }
    return response;
  }

  postJSON(path: string, body: unknown, origin?: string | null): Promise<Response> {
    return this.send(path, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      origin,
    });
  }

  // graphql は、名前が operation の画面の操作を送る。
  async graphql<T>(operation: string, variables: Record<string, unknown> = {}): Promise<T> {
    const response = await this.postJSON('/internal/graphql', {
      documentId: documentIdOf(operation),
      variables,
    });
    const result = (await response.json()) as { data?: T; errors?: unknown[] };
    expect(result.errors, JSON.stringify(result.errors)).toBeUndefined();
    return result.data!;
  }

  // viewerStatus は、ログインしているかを、GraphQL の viewer の応答の状態で返す。
  async viewerStatus(): Promise<number> {
    const response = await this.postJSON('/internal/graphql', {
      documentId: documentIdOf('RootViewerQuery'),
      variables: {},
    });
    const result = (await response.json()) as { errors?: { extensions?: { code?: string } }[] };
    return result.errors?.some((error) => error.extensions?.code === 'UNAUTHENTICATED')
      ? 401
      : response.status;
  }
}

// begin は、OIDC でのログイン (url の既定は /internal/auth/oidc) を始め、IdP の認可のエンドポイントの URL を返す。
async function begin(
  client: Client,
  path = '/internal/auth/oidc',
  body: unknown = {},
): Promise<URL> {
  const response = await client.postJSON(path, body);
  expect(response.status, await response.clone().text()).toBe(200);
  const { authorizationUrl } = (await response.json()) as { authorizationUrl: string };
  return new URL(authorizationUrl);
}

// authorize は、IdP の認可のエンドポイントを開き、Kotatsu に戻るリダイレクト先を返す。
async function authorize(authorizationURL: URL): Promise<URL> {
  const response = await fetch(authorizationURL, { redirect: 'manual' });
  expect(response.status).toBe(302);
  return new URL(response.headers.get('Location')!);
}

// callback は、IdP から Kotatsu に戻り、Kotatsu が返したリダイレクト先 (同じオリジンのパスとクエリ) を返す。
async function callback(client: Client, redirect: URL): Promise<string> {
  const response = await client.send(redirect.pathname + redirect.search);
  expect(response.status).toBe(303);
  return response.headers.get('Location')!;
}

// login は、identity で、始めから終わりまで OIDC でログインし、Kotatsu が返したリダイレクト先を返す。
async function login(client: Client, identity: Identity): Promise<string> {
  await nextIdentity(identity);
  return callback(client, await authorize(await begin(client)));
}

test.describe.configure({ mode: 'serial' });

test.afterEach(async () => {
  // 振る舞いを変えたまま終えると、後のテストが落ちる。
  await resetIdentity();
});

test('ログインのボタンから、IdP を通ってログインする', async ({ page }) => {
  await nextIdentity({
    subject: 'e2e-oidc-browser',
    username: 'e2e-oidc-browser',
    name: 'ブラウザの OIDC ユーザー',
    groups: ['kotatsu-members'],
  });
  await page.goto('/login');
  await page.getByRole('button', { name: 'E2E の IdPでログイン' }).click();
  await page.waitForURL((url) => url.pathname === '/');
  await expect(page.getByRole('button', { name: 'ブラウザの OIDC ユーザー' })).toBeVisible();
  // ログインした後の画面は、映像を複数のスレッドでデコードできる (設計書 10.4)。
  expect(await page.evaluate(() => crossOriginIsolated)).toBe(true);
});

test('別のサイトがポップアップで開いた認可の画面は、OIDC でログインしても、開いた側とのつながりを残す', async ({
  page,
}) => {
  await nextIdentity({
    subject: 'e2e-oidc-browser',
    username: 'e2e-oidc-browser',
    name: 'ブラウザの OIDC ユーザー',
    groups: ['kotatsu-members'],
  });
  // MCP のクライアントのサイトの代わりに、何もない画面から開く。
  await page.route('http://client.localhost/', (route) =>
    route.fulfill({ contentType: 'text/html', body: '<title>client</title>' }),
  );
  await page.goto('http://client.localhost/');
  const [popup] = await Promise.all([
    page.waitForEvent('popup'),
    page.evaluate((url) => void window.open(url), `${baseURL}/authorize?client_id=e2e`),
  ]);
  // ログインしていないので、ログインの画面へ移る。
  await popup.getByRole('button', { name: 'E2E の IdPでログイン' }).click();
  await popup.waitForURL((url) => url.pathname === '/authorize');
  expect(await popup.evaluate(() => window.opener !== null)).toBe(true);
});

test('ログインの始まりで、PKCE と state と nonce を付けて IdP へ送り、途中の控えを Cookie に入れる', async () => {
  const client = new Client();
  const url = await begin(client);
  expect(url.searchParams.get('client_id')).toBe('kotatsu');
  expect(url.searchParams.get('redirect_uri')).toBe(`${baseURL}/internal/auth/oidc/callback`);
  expect(url.searchParams.get('response_type')).toBe('code');
  expect(url.searchParams.get('code_challenge_method')).toBe('S256');
  expect(url.searchParams.get('code_challenge')).toBeTruthy();
  expect(url.searchParams.get('state')).toBeTruthy();
  expect(url.searchParams.get('nonce')).toBeTruthy();
  expect(client.cookies.has('kotatsu_oidc')).toBe(true);
});

test('IdP から戻ると、セッションの Cookie を付けて /login/return へ戻し、途中の控えを消す', async () => {
  const client = new Client();
  const location = await login(client, {
    subject: 'e2e-oidc-member',
    username: 'e2e-oidc-member',
    name: 'OIDC のメンバー',
    groups: ['kotatsu-members'],
  });
  expect(location).toBe('/login/return');
  expect(client.cookies.has('kotatsu_session')).toBe(true);
  expect(client.cookies.has('kotatsu_oidc')).toBe(false);
  const { viewer } = await client.graphql<{ viewer: { username: string; role: string } }>(
    'RootViewerQuery',
  );
  expect(viewer).toMatchObject({ username: 'e2e-oidc-member', role: 'MEMBER' });
});

test('state が違えば拒否し、セッションを作らずに途中の控えを消す', async () => {
  const client = new Client();
  await nextIdentity({
    subject: 'e2e-oidc-state',
    username: 'e2e-oidc-state',
    name: 'state',
    groups: ['kotatsu-members'],
  });
  const redirect = await authorize(await begin(client));
  redirect.searchParams.set('state', 'tampered');
  expect(await callback(client, redirect)).toBe('/login?error=oidc_invalid');
  expect(client.cookies.has('kotatsu_session')).toBe(false);
  expect(client.cookies.has('kotatsu_oidc')).toBe(false);
});

test('途中の控えの Cookie がないまま戻ると、拒否する', async () => {
  const client = new Client();
  await nextIdentity({
    subject: 'e2e-oidc-nocookie',
    username: 'e2e-oidc-nocookie',
    name: 'no cookie',
    groups: ['kotatsu-members'],
  });
  const redirect = await authorize(await begin(client));
  client.cookies.delete('kotatsu_oidc');
  expect(await callback(client, redirect)).toBe('/login?error=oidc_expired');
  expect(client.cookies.has('kotatsu_session')).toBe(false);
});

test('自動で作るユーザーには、当たったグループのうち強い方のロールを割り当てる', async () => {
  const client = new Client();
  expect(
    await login(client, {
      subject: 'e2e-oidc-admin',
      username: 'e2e-oidc-admin',
      name: 'OIDC の管理者',
      groups: ['kotatsu-viewers', 'kotatsu-admins', 'kotatsu-members'],
    }),
  ).toBe('/login/return');
  const { viewer } = await client.graphql<{ viewer: { role: string } }>('RootViewerQuery');
  expect(viewer.role).toBe('ADMIN');
});

test('どのグループにも当たらなければ、自動で作らずに拒否する', async () => {
  const client = new Client();
  expect(
    await login(client, {
      subject: 'e2e-oidc-outsider',
      username: 'e2e-oidc-outsider',
      name: '外の人',
      groups: ['someone-else'],
    }),
  ).toBe('/login?error=oidc_denied');
  expect(client.cookies.has('kotatsu_session')).toBe(false);
});

test('グループの claim がなければ、自動で作らずに拒否する', async () => {
  const client = new Client();
  expect(
    await login(client, {
      subject: 'e2e-oidc-nogroups',
      username: 'e2e-oidc-nogroups',
      name: 'グループなし',
      omitGroups: true,
    }),
  ).toBe('/login?error=oidc_denied');
});

test('自動で作るユーザーが、既存のユーザー名と重なれば、作らずに拒否する', async () => {
  const client = new Client();
  expect(
    await login(client, {
      subject: 'e2e-oidc-collision',
      username: localAdminUsername,
      name: '重なる人',
      groups: ['kotatsu-members'],
    }),
  ).toBe('/login?error=oidc_username_taken');
});

test('無効にしたユーザーは、IdP で通っても拒否する', async () => {
  const target = {
    subject: 'e2e-oidc-disabled',
    username: 'e2e-oidc-disabled',
    name: '無効にする人',
    groups: ['kotatsu-members'],
  };
  const user = new Client();
  expect(await login(user, target)).toBe('/login/return');
  const { viewer } = await user.graphql<{ viewer: { id: string } }>('RootViewerQuery');

  // 自動で作った管理者で、ログインした直後 (直近 10 分以内の認証) に無効にする。
  const admin = new Client();
  await login(admin, {
    subject: 'e2e-oidc-admin',
    username: 'e2e-oidc-admin',
    name: 'OIDC の管理者',
    groups: ['kotatsu-admins'],
  });
  await admin.graphql('usersDisableMutation', {
    id: viewer.id,
  });

  // 無効にした時点から、今のセッションも使えない。
  expect(await user.viewerStatus()).toBe(401);
  expect(await login(new Client(), target)).toBe('/login?error=oidc_denied');
});

test('設定の画面からの紐付けは、ほかのユーザーと紐付いた subject を拒否し、紐付けたら linked=oidc を付けて戻す', async () => {
  // OIDC と紐付いていないローカルのユーザーを、自動で作った管理者で作る。
  const admin = new Client();
  await login(admin, {
    subject: 'e2e-oidc-admin',
    username: 'e2e-oidc-admin',
    name: 'OIDC の管理者',
    groups: ['kotatsu-admins'],
  });
  const password = 'kotatsu-e2e-cedar-harbor-violet-17';
  await admin.graphql('usersCreateMutation', {
    input: {
      username: 'e2e-local',
      displayName: 'E2E のローカルユーザー',
      role: 'MEMBER',
      password,
    },
  });

  // パスワードでログインし、その場で認証アプリを登録する (第二要素は必須)。ログインした直後なので、紐付けに要る再認証を満たす。
  const local = new Client();
  expect(
    (await local.postJSON('/internal/auth/login', { username: 'e2e-local', password })).status,
  ).toBe(200);
  const enrollment = await local.postJSON('/internal/auth/login/totp/enrollment', {});
  const { secret } = (await enrollment.json()) as { secret: string };
  const confirmed = await local.postJSON('/internal/auth/login/totp/enrollment/confirm', {
    code: totp(secret),
  });
  expect(confirmed.status, await confirmed.clone().text()).toBe(200);
  expect(local.cookies.has('kotatsu_session')).toBe(true);

  // 戻すパスは、/ で始まり // で始まらないものだけを受け付ける。外のホストへは出さない。
  expect(
    (await local.postJSON('/internal/auth/oidc/link', { returnTo: '//evil.example/' })).status,
  ).toBe(400);
  expect(
    (await local.postJSON('/internal/auth/oidc/link', { returnTo: 'https://evil.example/' }))
      .status,
  ).toBe(400);

  // 既にほかのユーザー (自動で作った管理者) と紐付いた subject は拒否する。
  await nextIdentity({
    subject: 'e2e-oidc-admin',
    username: 'e2e-oidc-admin',
    name: 'OIDC の管理者',
    groups: ['kotatsu-admins'],
  });
  let redirect = await authorize(
    await begin(local, '/internal/auth/oidc/link', { returnTo: '/settings' }),
  );
  expect(await callback(local, redirect)).toBe('/settings?error=oidc_link_taken');

  await nextIdentity({
    subject: 'e2e-local-idp',
    username: 'e2e-local-idp',
    name: 'ローカルの IdP',
    groups: [],
  });
  redirect = await authorize(
    await begin(local, '/internal/auth/oidc/link', { returnTo: '/settings' }),
  );
  expect(await callback(local, redirect)).toBe('/settings?linked=oidc');

  // 紐付けた後は、IdP でそのユーザーとしてログインできる。グループに当たらなくても、作るわけではないので通る。
  const viaIdP = new Client();
  expect(
    await login(viaIdP, {
      subject: 'e2e-local-idp',
      username: 'e2e-local-idp',
      name: 'ローカルの IdP',
      groups: [],
    }),
  ).toBe('/login/return');
  const { viewer } = await viaIdP.graphql<{ viewer: { username: string } }>('RootViewerQuery');
  expect(viewer.username).toBe('e2e-local');
});

test('状態を変える /internal/auth/* の POST は、ほかのオリジンと Origin のないものを拒否する', async () => {
  const client = new Client();
  expect((await client.postJSON('/internal/auth/oidc', {}, 'http://evil.example')).status).toBe(
    403,
  );
  expect((await client.postJSON('/internal/auth/oidc', {}, null)).status).toBe(403);
  expect(client.cookies.has('kotatsu_oidc')).toBe(false);
});

test('ログアウトすると、セッションが消えて、再びログインが要る。GET ではログアウトしない', async () => {
  const client = new Client();
  await login(client, {
    subject: 'e2e-oidc-member',
    username: 'e2e-oidc-member',
    name: 'OIDC のメンバー',
    groups: ['kotatsu-members'],
  });
  // よそのページの画像のタグなどから、ログアウトさせられないようにする。
  expect((await client.send('/internal/auth/logout')).status).toBe(405);
  expect(await client.viewerStatus()).toBe(200);

  expect((await client.send('/internal/auth/logout', { method: 'POST' })).status).toBeLessThan(400);
  expect(client.cookies.has('kotatsu_session')).toBe(false);
  expect(await client.viewerStatus()).toBe(401);
});

test('今のセッションのほかをまとめて失効させると、ほかのセッションだけが入り直しになる', async () => {
  const identity = {
    subject: 'e2e-oidc-sessions',
    username: 'e2e-oidc-sessions',
    name: '2 つの端末',
    groups: ['kotatsu-members'],
  };
  const first = new Client();
  const second = new Client();
  await login(first, identity);
  await login(second, identity);

  const { revokeOtherSessions } = await first.graphql<{ revokeOtherSessions: number }>(
    'sessionsRevokeOthersMutation',
  );
  // 一式を共有するので、件数は決め打ちしない。
  expect(revokeOtherSessions).toBeGreaterThanOrEqual(1);
  expect(await first.viewerStatus()).toBe(200);
  expect(await second.viewerStatus()).toBe(401);
});
