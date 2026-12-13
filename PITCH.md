# dedub — Pitch

*Speak. It's written. Perfectly.*

---

## The one-liner

**Hold a button, talk, and polished text appears in any app — live, offline, in your language, for $29 once.**

No subscription. No cloud bill per word. No "your language isn't supported yet." No waiting for text while you're mid-sentence.

---

## Why now

Wispr Flow raised **$81 million** proving people will talk to their computers. But its model has three cracks everyone can see:

1. **It's a subscription.** $15/month, forever, for cloud inference you pay for *per word*.
2. **It's 100+ languages deep and shallow.** One cloud model stretched over 100+ languages means none is *tuned* to be the best.
3. **It needs the internet.** No offline mode, no privacy story.

The open-source world tried to answer — FreeFlow, Handy, and Hex are all good. But all three are **desktop apps with one fixed model, no streaming on most models, no Hindi, no cleanup pass, and no phone story.**

Nobody owns: *"the best dictation on your phone, in your language, offline."*

That's dedub.

---

## The comparison — what you actually get

Every row is something people complain about in the reviews. The right-hand column is dedub.

| What matters | FreeFlow (free) | Handy (free) | Hex (free) | Superwhisper ($849) | Wispr Flow ($15/mo) | **dedub ($29 once)** |
|---|:---:|:---:|:---:|:---:|:---:|:---:|
| **Works on your phone** | ✗ Mac only | ✗ Desktop | ✗ Desktop | ✗ Desktop-first | ✓ | **✓ Phone-first** |
| **Text appears while you speak** | ✗ After you stop | ✗ After you stop | ~ 2 of ~15 models | ✓ | ✓ | **✓ Every language, <500 ms** |
| **Works offline** | ✗ Groq cloud | ✓ | ✓ | ✓ | ✗ | **✓ Local first** |
| **Hindi + Hinglish** | ✗ | ✗ | ✗ | ✗ | ✓ (shallow) | **✓ Dedicated code-switch test set** |
| **Best model per language** | ✗ One model | ✗ One model | ✗ You pick | ✗ One model | ✗ One model, 100+ langs | **✓ Router picks per language** |
| **AI cleanup — punctuation, formatting, your vocabulary** | ✓ | ✗ | ~ Word swaps only | ✓ | ✓ | **✓ Local tiny-LLM (Pro)** |
| **Private by default** | ✗ | ✓ | ✓ | ✓ | ✗ | **✓** |
| **One-time price** | ✓ Free | ✓ Free | ✓ Free | ✓ $849 | ✗ $15/mo | **✓ $29 once** |
| **Quality gated by tests, not hope** | ✗ | ✗ | ✗ | ✗ | ✗ | **✓ WER thresholds block the release** |

**Read the last column down:** every ✗ and ~ in the competitor columns is a row where dedub says ✓. That's the pitch.

---

## The money — pricing and profitability

### What each player pays per word

| Product | Price | Their cost structure | Marginal cost per word |
|---|---|---|---|
| **Wispr Flow** | $15/mo ($12/mo annual) | Cloud inference (Canto-2), per user, forever | **High** — every word costs them money, every month |
| **Superwhisper** | $849 lifetime | On-device + BYO keys | ~Zero — but desktop-only, no phone, no Hindi |
| **FreeFlow** | Free | Groq cloud (user pays Groq) | Zero *for them* — zero *for you* too (it's free) |
| **Handy** | Free | On-device | Zero for them; zero revenue |
| **Hex** | Free | On-device | Zero for them; zero revenue |
| **dedub** | **$29 once** | On-device (int8/int4); cloud turbo only for hard clips | **~Zero** — inference runs on the user's phone |

### The break-even math customers will do in their heads

- **vs Wispr Flow:** a Wispr subscriber pays **$180/year**. dedub Pro is **$29, once**. You break even in **under 2 months** — then every month after is pure savings. Year five: Wispr has taken $900 from you; dedub took $29.
- **vs Superwhisper:** same one-time logic, at **1/29th the price** — and on your phone, which Superwhisper doesn't have.
- **vs the free apps:** free is great — until you need streaming, offline, Hindi, or cleanup. Those rows are empty in all three. dedub charges for what the free apps don't have.

### Why dedub can afford $29 once

Because **the user's phone does the work.** No GPU farm, no per-word cloud bill, no marginal cost to grow. After store fees (~15–30%), a $29 sale keeps **$20–25 with near-zero ongoing cost**. Wispr needs your subscription to survive; dedub profits on day one and keeps profiting on every sale forever.

**The strategic read:** the free apps prove the demand. Wispr proves the price tolerance. Superwhisper proves people will pay once for local AI. dedub is the only product that combines all three lessons — phone-first, one-time price, best-per-language quality.

---

## The speed and quality verdict (honest version)

### Speed — yes, it matches or beats them

| | First text while speaking | Final text on commit |
|---|---|---|
| **dedub** | **<500 ms** (20 M streaming model) | **Sub-second** (Parakeet TDT: ~3,333× real-time; Whisper-small on iPhone 13 mini: ~360 ms with Core ML) |
| Wispr Flow | Live-ish, but cloud round-trip | Cloud round-trip |
| Superwhisper | Live transcript (desktop) | Local |
| FreeFlow | Nothing while speaking | ~1 s via Groq LPU |
| Handy / Hex | Nothing (Handy) / 2 models (Hex) | Local |

The two-pass design is the weapon: a tiny streaming model shows live partials *while you speak* (first words in under half a second), then the best model for that language commits the final version when you pause. **Nobody streams for every language — Hex streams for 2 models, everyone else streams for none.**

### Quality — yes, "best only" is enforced, not hoped

- The **router picks the strongest model per language** (Parakeet TDT for EN/ES/PT + 22 European languages, Whisper-small for Hindi/Hinglish) instead of one model stretched over everything.
- The **eval harness gates every release**: a language ships only when its recorded fixtures pass WER thresholds (≤8% EN/ES/PT, ≤12% HI, plus a dedicated Hinglish code-switch test set nobody else has).
- The **hard-clip detector** sends genuinely hard clips to a cloud turbo model — so the local result is best-only *without* paying cloud cost for every sentence.

### Hex, head-to-head — the strongest rival

**Speed.** Hex streams live with only **2 of its ~15 models** (English-focused); pick any other and you wait in silence. dedub streams in **every language it ships** — first words in <500 ms. The one place Hex is faster: heavy-model throughput on a desktop with spare compute (e.g., Whisper large-v3-turbo). dedub's answer is the hard-clip detector — hard clips go to cloud turbo, everyday dictation stays local and sub-second. On a phone, dedub feels as instant as Hex feels on a desk.

**Accuracy.** Hex's quality is whatever model *you* pick — excellent if you're a power user who knows Parakeet from Whisper, absent if you aren't. There is no Hindi, no Hinglish, no quality gate, and no cleanup beyond word swaps. dedub's router picks the best model per language automatically, WER thresholds block releases, and a dedicated Hinglish code-switch test set exists that nobody else has. The one clip class where Hex's big desktop models could edge dedub's local ones — genuinely hard audio — is exactly what the hard-clip detector routes to cloud turbo.

**Verdict.** Equal on the everyday path, better wherever Hex is silent (Hinglish), unenforced (model-picking), or unstreamed (13 of 15 models). Hex wins the desk; dedub wins the pocket.

### The honest caveat

Wispr has 100+ languages today; dedub ships 5 at launch (English, Spanish, Portuguese, Hindi, Hinglish). That's deliberate: **depth beats breadth.** Each new language is a tested pack, not a code change — the 22 extra European languages Parakeet already covers are future packs that point at the same model. And Hex (10.5k stars, cross-platform, ~15-model picker) is the strongest open-source rival — but it has no phone, no Hindi, no router, and no eval gate. Those four gaps are dedub's wedge.

---

## The close

> **Wispr Flow is $15/month forever and needs the internet. Superwhisper is $849 and lives on your desk. The free apps are desktop-only, single-model, and silent while you speak.**
>
> **dedub is $29 once, lives in your pocket, works offline, speaks Hinglish, streams text live in every language it supports — and every language it ships had to pass a quality gate to earn its spot.**
>
> **Talk. It's written. Perfectly.**

---

*Full technical blueprint: [ARCHITECTURE.md](ARCHITECTURE.md) · Competitor deep-dive: [competitors.csv](competitors.csv)*
