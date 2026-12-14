// KIN-373: what today's product does not keep or show: the text of changes, an agent's words while it works. Written by
// hand around the demo's real tasks, file names and results. The plan says which server part each of them needs.
export type LineKind = " " | "+" | "-" | "@" | "<" | ">";
export interface FileChange {
  path: string;
  added: number;
  removed: number;
  isNew?: boolean;
  lines: [LineKind, string][];
}

export const BACKFILL: FileChange[] = [
  {
    path: "jobs/backfill_ledger.py",
    added: 24,
    removed: 2,
    lines: [
      ["@", "def run(start, end)"],
      [" ", "def run(start: date, end: date, dry_run: bool = True) -> Report:"],
      ["-", "    for day in days(start, end):"],
      ["-", "        load_day(day)"],
      ["+", "    report = Report(dry_run=dry_run)"],
      ["+", "    for day in days(start, end):"],
      ["+", "        key = f\"ledger-backfill:{day:%Y-%m-%d}\""],
      ["+", "        if checkpoints.done(key):"],
      ["+", "            report.skipped += 1"],
      ["+", "            continue"],
      ["+", "        rows = ledger.rows_for(day)"],
      ["+", "        if not dry_run:"],
      ["+", "            with db.transaction():"],
      ["+", "                ledger.upsert(rows)"],
      ["+", "                checkpoints.mark(key)"],
      ["+", "        report.add(day, len(rows))"],
      ["+", "        metrics.gauge(\"backfill.days_left\", days_left(day, end))"],
      [" ", "    return report"],
      ["@", "def main()"],
      [" ", "def main() -> None:"],
      [" ", "    args = parser.parse_args()"],
      ["+", "    if not args.apply:"],
      ["+", "        log.info(\"dry run: nothing is written, add --apply\")"],
      ["+", "    report = run(args.start, args.end, dry_run=not args.apply)"],
      ["+", "    print(report.as_table())"],
    ],
  },
  {
    path: "tests/jobs/test_backfill_ledger.py",
    added: 19,
    removed: 0,
    isNew: true,
    lines: [
      ["+", "def test_second_run_changes_nothing(ledger):"],
      ["+", "    run(Q3_START, Q3_END, dry_run=False)"],
      ["+", "    before = ledger.snapshot()"],
      ["+", "    report = run(Q3_START, Q3_END, dry_run=False)"],
      ["+", "    assert report.skipped == 92"],
      ["+", "    assert ledger.snapshot() == before"],
      ["+", ""],
      ["+", "def test_dry_run_writes_nothing(ledger):"],
      ["+", "    report = run(Q3_START, Q3_END)"],
      ["+", "    assert report.rows > 0"],
      ["+", "    assert ledger.is_empty()"],
    ],
  },
];

export const APPLE_PAY: FileChange[] = [
  {
    path: "src/checkout/ApplePayButton.tsx",
    added: 21,
    removed: 0,
    isNew: true,
    lines: [
      ["+", "export function ApplePayButton({ order }: { order: Order }) {"],
      ["+", "  const available = useApplePayAvailable();"],
      ["+", "  if (!available) return null;"],
      ["+", "  const pay = async () => {"],
      ["+", "    const session = new ApplePaySession(3, request(order));"],
      ["+", "    session.onvalidatemerchant = async (e) =>"],
      ["+", "      session.completeMerchantValidation(await validate(e.validationURL));"],
      ["+", "    session.begin();"],
      ["+", "  };"],
    ],
  },
  {
    path: "src/checkout/PaymentMethods.tsx",
    added: 3,
    removed: 1,
    lines: [
      ["@", "export function PaymentMethods"],
      [" ", "  return ("],
      ["-", "    <CardForm order={order} />"],
      ["+", "    <>"],
      ["+", "      <ApplePayButton order={order} />"],
      ["+", "      <CardForm order={order} />"],
    ],
  },
];

export const CONFLICT: FileChange[] = [
  {
    path: "internal/payouts/fx.go",
    added: 4,
    removed: 2,
    lines: [
      ["@", "func Convert(p Payout)"],
      [" ", "func Convert(p Payout, rates Rates) (Payout, error) {"],
      ["@", "    В задаче: курс на день расчёта"],
      ["<", "    rate, err := rates.At(p.Currency, p.SettledAt)"],
      ["<", "    p.Rate = rate"],
      ["@", "    В dev: последний курс, устаревший не принимаем"],
      [">", "    rate, err := rates.Latest(p.Currency)"],
      [">", "    if rate.IsStale() { return p, ErrStaleRate }"],
      [" ", "    if err != nil { return p, err }"],
      [" ", "    p.Amount = p.Amount.Mul(rate).Round(p.Currency)"],
    ],
  },
];

export interface Said {
  who: "you" | "agent" | "did" | "thinks" | "new";
  text: string;
  detail?: string;
}

const talk: Record<string, Said[]> = {
  "Add Apple Pay to checkout": [
    { who: "agent", text: "Серверная часть готова, проверка продавца работает. Теперь добавляю кнопку в оформление заказа." },
    { who: "did", text: "Прочитал 6 файлов", detail: "src/checkout/PaymentMethods.tsx, CardForm.tsx, useOrder.ts и ещё 3" },
    { who: "did", text: "Создал ApplePayButton.tsx", detail: "+21 строка" },
    { who: "new", text: "Новое с прошлого раза" },
    { who: "did", text: "Изменил PaymentMethods.tsx", detail: "+3 −1" },
    { who: "thinks", text: "Кнопка должна прятаться там, где Apple Pay недоступен. Проверю, не прыгает ли форма карты, пока доступность неизвестна: если место не занять заранее, человек промахнётся." },
    { who: "did", text: "Запустил npm test", detail: "идёт 40 с" },
  ],
  "Backfill job for the Q3 ledger": [
    { who: "agent", text: "Готово. Задание проходит квартал по дням и помнит, какие дни уже перенесены, поэтому его можно спокойно запускать второй раз." },
    { who: "agent", text: "По умолчанию оно только показывает, что изменит. Чтобы записать, нужен ключ --apply." },
    { who: "did", text: "Codex проверил код", detail: "Замечаний нет: изменение небольшое, покрыто тестами и совпадает с планом" },
    { who: "did", text: "Открыл PR #178", detail: "CI зелёный, прошёл 41 тест" },
  ],
  "Encrypt card fingerprints at rest": [
    { who: "you", text: "Приложил нашу политику KMS. Поиск по отпечатку будет работать во время переноса?" },
    { who: "agent", text: "Да. Сначала добавим слепой индекс и заполним его, потом переключим на него поиск и только после этого зашифруем открытую колонку. Поиск повторных карт не прервётся." },
  ],
  "Settle payouts in the merchant's currency": [
    { who: "agent", text: "Выплаты считаются по курсу на день расчёта, курс сохраняется вместе с выплатой." },
    { who: "did", text: "Codex проверил код", detail: "Замечаний нет" },
    { who: "did", text: "Открыл PR #105", detail: "CI зелёный" },
    { who: "agent", text: "Слить не получилось. Пока я работал, в dev поменяли internal/payouts/fx.go: там теперь берут последний курс и отказываются от устаревшего. Мне нужно понять, какое правило главное." },
  ],
};
export const talkOf = (title: string): Said[] => talk[title] ?? [];

export interface Todo {
  text: string;
  state: "done" | "now" | "next";
}
export const TODO: Todo[] = [
  { text: "Проверка продавца на сервере", state: "done" },
  { text: "Кнопка Apple Pay", state: "done" },
  { text: "Кнопка в списке способов оплаты", state: "now" },
  { text: "Тесты: есть Apple Pay, нет Apple Pay, отказ банка", state: "next" },
  { text: "Открыть PR и пройти CI", state: "next" },
];

export const LOG = [
  "20:54:04  claude: started in checkout-web, branch feature/MB6BF2AD…",
  "20:55:31  read src/checkout/PaymentMethods.tsx",
  "20:58:12  write src/checkout/ApplePayButton.tsx (+21)",
  "21:06:40  edit src/checkout/PaymentMethods.tsx (+3 -1)",
  "21:08:41  $ npm test",
  "21:09:20   PASS  src/checkout/CardForm.test.tsx",
];

export const changesOf = (title: string): FileChange[] =>
  title === "Backfill job for the Q3 ledger" ? BACKFILL : title === "Add Apple Pay to checkout" ? APPLE_PAY : title === "Settle payouts in the merchant's currency" ? CONFLICT : [];
