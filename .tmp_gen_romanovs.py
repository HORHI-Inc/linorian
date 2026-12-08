# -*- coding: utf-8 -*-
"""Generate fixtures/demo/romanovs.json (temporary generator, deleted after use)."""
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def D(raw, cal="julian", prec="day", qual="exact"):
    return {"raw": raw, "calendar": cal, "precision": prec, "qualifier": qual}


def N(kind, given, surname, patronymic, language, preferred=False):
    return {
        "kind": kind,
        "given": given,
        "surname": surname,
        "patronymic": patronymic,
        "language": language,
        "preferred": preferred,
    }


def P(key, sex, names, birth, death, birth_place, death_place):
    return {
        "key": key,
        "sex": sex,
        "livingStatus": "deceased",
        "names": names,
        "events": [
            {"kind": "birth", "date": birth, "place": birth_place},
            {"kind": "death", "date": death, "place": death_place},
        ],
    }


def U(key, partners, start, status="widowed"):
    return {
        "key": key,
        "kind": "marriage",
        "status": status,
        "partners": partners,
        "start": start,
    }


def L(parent, child, kind="biological", certainty="confirmed"):
    return {"parent": parent, "child": child, "kind": kind, "certainty": certainty}


persons = [
    P("michael-i", "male",
      [N("birth", "Михаил", "Романов", "Фёдорович", "ru", True)],
      D("12 июля 1596"), D("13 июля 1645"), "Москва", "Москва"),
    P("eudoxia-streshneva", "female",
      [N("birth", "Евдокия", "Стрешнева", "Лукьяновна", "ru"),
       N("married", "Евдокия", "Романова", "Лукьяновна", "ru", True)],
      D("1608", prec="year"), D("18 августа 1645"), "Мещовск", "Москва"),
    P("alexis-i", "male",
      [N("birth", "Алексей", "Романов", "Михайлович", "ru", True)],
      D("9 марта 1629"), D("29 января 1676"), "Москва", "Москва"),
    P("maria-miloslavskaya", "female",
      [N("birth", "Мария", "Милославская", "Ильинична", "ru"),
       N("married", "Мария", "Романова", "Ильинична", "ru", True)],
      D("1 апреля 1624"), D("3 марта 1669"), "Москва", "Москва"),
    P("natalia-naryshkina", "female",
      [N("birth", "Наталья", "Нарышкина", "Кирилловна", "ru"),
       N("married", "Наталья", "Романова", "Кирилловна", "ru", True)],
      D("22 августа 1651"), D("25 января 1694"), "Москва", "Москва"),
    P("feodor-iii", "male",
      [N("birth", "Фёдор", "Романов", "Алексеевич", "ru", True)],
      D("30 мая 1661"), D("27 апреля 1682"), "Москва", "Москва"),
    P("ivan-v", "male",
      [N("birth", "Иван", "Романов", "Алексеевич", "ru", True),
       N("alias", "Иоанн", "Романов", "Алексеевич", "ru")],
      D("27 августа 1666"), D("29 января 1696"), "Москва", "Москва"),
    P("praskovia-saltykova", "female",
      [N("birth", "Прасковья", "Салтыкова", "Фёдоровна", "ru"),
       N("married", "Прасковья", "Романова", "Фёдоровна", "ru", True)],
      D("12 октября 1664"), D("13 октября 1723"), "Москва", "Санкт-Петербург"),
    P("anna-ioannovna", "female",
      [N("birth", "Анна", "Романова", "Иоанновна", "ru", True),
       N("alias", "Анна", "Романова", "Ивановна", "ru")],
      D("28 января 1693"), D("17 октября 1740"), "Москва", "Санкт-Петербург"),
    P("catherine-ivanovna", "female",
      [N("birth", "Екатерина", "Романова", "Иоанновна", "ru", True),
       N("alias", "Екатерина", "Романова", "Ивановна", "ru"),
       N("married", "Екатерина", "Мекленбург-Шверинская", "Иоанновна", "ru")],
      D("29 октября 1691"), D("14 июня 1733"), "Москва", "Санкт-Петербург"),
    P("anna-leopoldovna", "female",
      [N("birth", "Елизавета Катарина Кристина", "Мекленбург-Шверинская", "", "de"),
       N("religious", "Анна", "Романова", "Леопольдовна", "ru", True)],
      D("7 декабря 1718"), D("8 марта 1746"), "Росток", "Холмогоры"),
    P("ivan-vi", "male",
      [N("birth", "Иван", "Романов", "Антонович", "ru", True),
       N("alias", "Иоанн", "Романов", "Антонович", "ru")],
      D("12 августа 1740"), D("5 июля 1764"), "Санкт-Петербург", "Шлиссельбург"),
    P("peter-i", "male",
      [N("birth", "Пётр", "Романов", "Алексеевич", "ru", True)],
      D("30 мая 1672"), D("28 января 1725"), "Москва", "Санкт-Петербург"),
    P("evdokia-lopukhina", "female",
      [N("birth", "Евдокия", "Лопухина", "Фёдоровна", "ru"),
       N("married", "Евдокия", "Романова", "Фёдоровна", "ru", True)],
      D("30 июля 1669"), D("27 августа 1731"), "Москва", "Москва"),
    P("catherine-i", "female",
      [N("birth", "Марта", "Скавронская", "", "ru"),
       N("religious", "Екатерина", "Романова", "Алексеевна", "ru", True)],
      D("5 апреля 1684", qual="about"), D("6 мая 1727"), "Лифляндия", "Санкт-Петербург"),
    P("alexei-petrovich", "male",
      [N("birth", "Алексей", "Романов", "Петрович", "ru", True)],
      D("18 февраля 1690"), D("26 июня 1718"), "Преображенское", "Санкт-Петербург"),
    P("charlotte-brunswick", "female",
      [N("birth", "Шарлотта Кристина София", "Брауншвейг-Вольфенбюттельская", "", "de", True),
       N("married", "Шарлотта Кристина София", "Романова", "", "ru")],
      D("19 августа 1694"), D("21 октября 1715"), "Вольфенбюттель", "Санкт-Петербург"),
    P("peter-ii", "male",
      [N("birth", "Пётр", "Романов", "Алексеевич", "ru", True)],
      D("12 октября 1715"), D("19 января 1730"), "Санкт-Петербург", "Москва"),
    P("anna-petrovna", "female",
      [N("birth", "Анна", "Романова", "Петровна", "ru", True),
       N("married", "Анна", "Гольштейн-Готторпская", "Петровна", "ru")],
      D("27 января 1708"), D("4 мая 1728"), "Москва", "Киль"),
    P("karl-friedrich", "male",
      [N("birth", "Карл Фридрих", "Гольштейн-Готторпский", "", "de", True)],
      D("1700", prec="year"), D("1739", prec="year"), "Стокгольм", "Рольфсхаген"),
    P("elizabeth", "female",
      [N("birth", "Елизавета", "Романова", "Петровна", "ru", True)],
      D("18 декабря 1709"), D("25 декабря 1761"), "Коломенское", "Санкт-Петербург"),
    P("peter-iii", "male",
      [N("birth", "Карл Петер Ульрих", "Гольштейн-Готторпский", "", "de"),
       N("religious", "Пётр", "Романов", "Фёдорович", "ru", True)],
      D("10 февраля 1728"), D("6 июля 1762"), "Киль", "Ропша"),
    P("catherine-ii", "female",
      [N("birth", "София Августа Фредерика", "Ангальт-Цербстская", "", "de"),
       N("religious", "Екатерина", "Романова", "Алексеевна", "ru", True)],
      D("21 апреля 1729"), D("6 ноября 1796"), "Штеттин", "Санкт-Петербург"),
    P("paul-i", "male",
      [N("birth", "Павел", "Романов", "Петрович", "ru", True)],
      D("20 сентября 1754"), D("12 марта 1801"), "Санкт-Петербург", "Санкт-Петербург"),
    P("maria-feodorovna-wurttemberg", "female",
      [N("birth", "София Доротея Августа Луиза", "Вюртембергская", "", "de"),
       N("religious", "Мария", "Романова", "Фёдоровна", "ru", True)],
      D("14 октября 1759"), D("24 октября 1828"), "Штеттин", "Санкт-Петербург"),
    P("alexander-i", "male",
      [N("birth", "Александр", "Романов", "Павлович", "ru", True)],
      D("12 декабря 1777"), D("19 ноября 1825"), "Санкт-Петербург", "Таганрог"),
    P("elizabeth-alexeievna", "female",
      [N("birth", "Луиза Мария Августа", "Баденская", "", "de"),
       N("religious", "Елизавета", "Романова", "Алексеевна", "ru", True)],
      D("13 января 1779"), D("4 мая 1826"), "Карлсруэ", "Белёв"),
    P("nicholas-i", "male",
      [N("birth", "Николай", "Романов", "Павлович", "ru", True)],
      D("25 июня 1796"), D("18 февраля 1855"), "Царское Село", "Санкт-Петербург"),
    P("alexandra-feodorovna-prussia", "female",
      [N("birth", "Фридерика Луиза Шарлотта Вильгельмина", "Прусская", "", "de"),
       N("religious", "Александра", "Романова", "Фёдоровна", "ru", True)],
      D("2 июля 1798"), D("20 октября 1860"), "Потсдам", "Царское Село"),
    P("alexander-ii", "male",
      [N("birth", "Александр", "Романов", "Николаевич", "ru", True)],
      D("17 апреля 1818"), D("1 марта 1881"), "Москва", "Санкт-Петербург"),
    P("maria-alexandrovna-hessen", "female",
      [N("birth", "Максимилиана Вильгельмина Августа София Мария", "Гессенская", "", "de"),
       N("religious", "Мария", "Романова", "Александровна", "ru", True)],
      D("27 июля 1824"), D("22 мая 1880"), "Дармштадт", "Санкт-Петербург"),
    P("alexander-iii", "male",
      [N("birth", "Александр", "Романов", "Александрович", "ru", True)],
      D("26 февраля 1845"), D("20 октября 1894"), "Санкт-Петербург", "Ливадия"),
    P("maria-feodorovna-dagmar", "female",
      [N("birth", "Мария София Фредерика Дагмар", "Датская", "", "da"),
       N("religious", "Мария", "Романова", "Фёдоровна", "ru", True)],
      D("14 ноября 1847"), D("13 октября 1928", cal="gregorian"), "Копенгаген", "Видёре, Дания"),
    P("nicholas-ii", "male",
      [N("birth", "Николай", "Романов", "Александрович", "ru", True)],
      D("6 мая 1868"), D("17 июля 1918", cal="gregorian"), "Царское Село", "Екатеринбург"),
    P("alexandra-feodorovna-hesse", "female",
      [N("birth", "Виктория Алиса Елена Луиза Беатриса", "Гессен-Дармштадтская", "", "de"),
       N("religious", "Александра", "Романова", "Фёдоровна", "ru", True)],
      D("25 мая 1872"), D("17 июля 1918", cal="gregorian"), "Дармштадт", "Екатеринбург"),
    P("olga-nikolaevna", "female",
      [N("birth", "Ольга", "Романова", "Николаевна", "ru", True)],
      D("3 ноября 1895"), D("17 июля 1918", cal="gregorian"), "Царское Село", "Екатеринбург"),
    P("tatiana-nikolaevna", "female",
      [N("birth", "Татьяна", "Романова", "Николаевна", "ru", True)],
      D("29 мая 1897"), D("17 июля 1918", cal="gregorian"), "Петергоф", "Екатеринбург"),
    P("maria-nikolaevna", "female",
      [N("birth", "Мария", "Романова", "Николаевна", "ru", True)],
      D("14 июня 1899"), D("17 июля 1918", cal="gregorian"), "Петергоф", "Екатеринбург"),
    P("anastasia-nikolaevna", "female",
      [N("birth", "Анастасия", "Романова", "Николаевна", "ru", True)],
      D("5 июня 1901"), D("17 июля 1918", cal="gregorian"), "Петергоф", "Екатеринбург"),
    P("alexei-nikolaevich", "male",
      [N("birth", "Алексей", "Романов", "Николаевич", "ru", True)],
      D("30 июля 1904"), D("17 июля 1918", cal="gregorian"), "Петергоф", "Екатеринбург"),
]

unions = [
    U("michael-eudoxia", ["michael-i", "eudoxia-streshneva"], D("1626", prec="year")),
    U("alexis-maria-miloslavskaya", ["alexis-i", "maria-miloslavskaya"], D("1648", prec="year")),
    U("alexis-natalia-naryshkina", ["alexis-i", "natalia-naryshkina"], D("1671", prec="year")),
    U("ivan-v-praskovia", ["ivan-v", "praskovia-saltykova"], D("1684", prec="year")),
    U("peter-i-evdokia", ["peter-i", "evdokia-lopukhina"], D("1689", prec="year"), status="divorced"),
    U("peter-i-catherine", ["peter-i", "catherine-i"], D("1712", prec="year")),
    U("alexei-charlotte", ["alexei-petrovich", "charlotte-brunswick"], D("1711", prec="year")),
    U("anna-karl-friedrich", ["anna-petrovna", "karl-friedrich"], D("1725", prec="year")),
    U("peter-iii-catherine-ii", ["peter-iii", "catherine-ii"], D("1745", prec="year")),
    U("paul-i-maria-feodorovna", ["paul-i", "maria-feodorovna-wurttemberg"], D("1776", prec="year")),
    U("alexander-i-elizabeth", ["alexander-i", "elizabeth-alexeievna"], D("1793", prec="year")),
    U("nicholas-i-alexandra", ["nicholas-i", "alexandra-feodorovna-prussia"], D("1817", prec="year")),
    U("alexander-ii-maria-alexandrovna", ["alexander-ii", "maria-alexandrovna-hessen"], D("1841", prec="year")),
    U("alexander-iii-maria-feodorovna", ["alexander-iii", "maria-feodorovna-dagmar"], D("1866", prec="year")),
    U("nicholas-ii-alexandra", ["nicholas-ii", "alexandra-feodorovna-hesse"], D("1894", prec="year")),
]

links = [
    L("michael-i", "alexis-i"),
    L("eudoxia-streshneva", "alexis-i"),
    L("alexis-i", "feodor-iii"),
    L("maria-miloslavskaya", "feodor-iii"),
    L("alexis-i", "ivan-v"),
    L("maria-miloslavskaya", "ivan-v"),
    L("alexis-i", "peter-i"),
    L("natalia-naryshkina", "peter-i"),
    L("ivan-v", "anna-ioannovna"),
    L("praskovia-saltykova", "anna-ioannovna"),
    L("ivan-v", "catherine-ivanovna"),
    L("praskovia-saltykova", "catherine-ivanovna"),
    L("catherine-ivanovna", "anna-leopoldovna"),
    L("anna-leopoldovna", "ivan-vi"),
    L("peter-i", "alexei-petrovich"),
    L("evdokia-lopukhina", "alexei-petrovich"),
    L("peter-i", "anna-petrovna"),
    L("catherine-i", "anna-petrovna"),
    L("peter-i", "elizabeth"),
    L("catherine-i", "elizabeth"),
    L("alexei-petrovich", "peter-ii"),
    L("charlotte-brunswick", "peter-ii"),
    L("anna-petrovna", "peter-iii"),
    L("karl-friedrich", "peter-iii"),
    L("peter-iii", "paul-i", kind="social", certainty="confirmed"),
    L("catherine-ii", "paul-i"),
    L("paul-i", "alexander-i"),
    L("maria-feodorovna-wurttemberg", "alexander-i"),
    L("paul-i", "nicholas-i"),
    L("maria-feodorovna-wurttemberg", "nicholas-i"),
    L("nicholas-i", "alexander-ii"),
    L("alexandra-feodorovna-prussia", "alexander-ii"),
    L("alexander-ii", "alexander-iii"),
    L("maria-alexandrovna-hessen", "alexander-iii"),
    L("alexander-iii", "nicholas-ii"),
    L("maria-feodorovna-dagmar", "nicholas-ii"),
    L("nicholas-ii", "olga-nikolaevna"),
    L("alexandra-feodorovna-hesse", "olga-nikolaevna"),
    L("nicholas-ii", "tatiana-nikolaevna"),
    L("alexandra-feodorovna-hesse", "tatiana-nikolaevna"),
    L("nicholas-ii", "maria-nikolaevna"),
    L("alexandra-feodorovna-hesse", "maria-nikolaevna"),
    L("nicholas-ii", "anastasia-nikolaevna"),
    L("alexandra-feodorovna-hesse", "anastasia-nikolaevna"),
    L("nicholas-ii", "alexei-nikolaevich"),
    L("alexandra-feodorovna-hesse", "alexei-nikolaevich"),
]

data = {
    "title": "Династия Романовых",
    "description": (
        "Демонстрационный набор LINORIAN: династия Романовых с 1613 по 1917 год. "
        "40 персон — цари и императоры, их супруги и дети, обеспечивающие преемственность; "
        "15 союзов и 46 связей родитель–ребёнок. Все персоны умершие. "
        "Данные публичные, собраны по открытым источникам и не являются первоисточником; "
        "для продакшена нужна сверка с архивными документами."
    ),
    "sources": [
        {"title": "Романовы — Википедия", "url": "https://ru.wikipedia.org/wiki/Романовы"},
        {"title": "Правители Российского государства — Википедия", "url": "https://ru.wikipedia.org/wiki/Правители_Российского_государства"},
        {"title": "Николай II — Википедия", "url": "https://ru.wikipedia.org/wiki/Николай_II"},
        {"title": "Романовы — Большая российская энциклопедия", "url": "https://old.bigenc.ru/domestic_history/text/v/3514210"},
    ],
    "persons": persons,
    "unions": unions,
    "links": links,
}

# ----------------------------- validation -----------------------------
SLUG = re.compile(r"^[a-z0-9]+(?:-[a-z0-9]+)*$")
PERSON_KEYS = {p["key"] for p in persons}
assert len(persons) == 40, len(persons)
assert len(unions) == 15, len(unions)
assert len(links) == 46, len(links)
assert len(PERSON_KEYS) == len(persons), "duplicate person keys"

for p in persons:
    assert SLUG.match(p["key"]), p["key"]
    assert p["sex"] in {"male", "female"}, p["key"]
    assert p["livingStatus"] == "deceased", p["key"]
    assert p["names"], p["key"]
    assert sum(1 for n in p["names"] if n["preferred"]) == 1, p["key"]
    for n in p["names"]:
        assert n["kind"] in {"birth", "married", "alias", "patronymic", "religious", "other"}, (p["key"], n)
        assert n["given"] and n["surname"] and n["language"], (p["key"], n)
    assert [e["kind"] for e in p["events"]] == ["birth", "death"], p["key"]
    for e in p["events"]:
        assert e["place"], (p["key"], e)
        dt = e["date"]
        assert dt["calendar"] in {"julian", "gregorian"}, (p["key"], dt)
        assert dt["precision"] in {"day", "month", "year"}, (p["key"], dt)
        assert dt["qualifier"] in {"exact", "about"}, (p["key"], dt)
        assert dt["raw"], (p["key"], dt)

union_keys = set()
for u in unions:
    assert SLUG.match(u["key"]) and u["key"] not in union_keys, u["key"]
    union_keys.add(u["key"])
    assert u["kind"] == "marriage", u["key"]
    assert u["status"] in {"widowed", "divorced", "ended"}, (u["key"], u["status"])
    assert len(u["partners"]) == 2 and len(set(u["partners"])) == 2, u["key"]
    for partner in u["partners"]:
        assert partner in PERSON_KEYS, (u["key"], partner)
    assert u["start"]["calendar"] == "julian", u["key"]
    assert u["start"]["precision"] in {"day", "month", "year"}, u["key"]
    assert u["start"]["qualifier"] in {"exact", "about"}, u["key"]

link_triples = set()
for link in links:
    assert link["parent"] in PERSON_KEYS, link
    assert link["child"] in PERSON_KEYS, link
    assert link["parent"] != link["child"], link
    assert link["kind"] in {"biological", "social"}, link
    assert link["certainty"] in {"confirmed", "probable", "disputed", "unknown"}, link
    triple = (link["parent"], link["child"], link["kind"])
    assert triple not in link_triples, triple
    link_triples.add(triple)

# Dates: before 1918 must be Julian; 1918+ may be Gregorian. Birth before death.
def year_of(raw):
    m = re.search(r"(\d{4})", raw)
    assert m, raw
    return int(m.group(1))


years = {}
for p in persons:
    b, dth = p["events"]
    by, dy = year_of(b["date"]["raw"]), year_of(dth["date"]["raw"])
    years[p["key"]] = (by, dy)
    assert by < dy, (p["key"], by, dy)
    if by < 1918:
        assert b["date"]["calendar"] == "julian", (p["key"], b)
    if dy < 1918:
        assert dth["date"]["calendar"] == "julian", (p["key"], dth)
    assert dy <= 1928, (p["key"], dy)

# Parent must be born before child; parent must not die before child's birth.
for link in links:
    pby, pdy = years[link["parent"]]
    cby, _ = years[link["child"]]
    assert pby < cby, link
    assert pdy >= cby, link

# Union start after both partners' births and not after either death.
for u in unions:
    uy = year_of(u["start"]["raw"])
    for partner in u["partners"]:
        by, dy = years[partner]
        assert by <= uy <= dy, (u["key"], partner, by, uy, dy)

# Connected graph: parent-child plus unions.
adj = {p["key"]: set() for p in persons}
for link in links:
    adj[link["parent"]].add(link["child"])
    adj[link["child"]].add(link["parent"])
for u in unions:
    a, b = u["partners"]
    adj[a].add(b)
    adj[b].add(a)
seen = set()
stack = [persons[0]["key"]]
while stack:
    cur = stack.pop()
    if cur in seen:
        continue
    seen.add(cur)
    stack.extend(adj[cur] - seen)
assert seen == PERSON_KEYS, ("disconnected", PERSON_KEYS - seen)

# Sources.
assert 2 <= len(data["sources"]) <= 4
for s in data["sources"]:
    assert s["title"] and s["url"].startswith("https://"), s

# Ensure all 18 reigning monarchs are present.
monarchs = {
    "michael-i", "alexis-i", "feodor-iii", "ivan-v", "peter-i", "catherine-i",
    "peter-ii", "anna-ioannovna", "ivan-vi", "elizabeth", "peter-iii",
    "catherine-ii", "paul-i", "alexander-i", "nicholas-i", "alexander-ii",
    "alexander-iii", "nicholas-ii",
}
assert monarchs <= PERSON_KEYS, monarchs - PERSON_KEYS

out = ROOT / "fixtures" / "demo" / "romanovs.json"
out.parent.mkdir(parents=True, exist_ok=True)
out.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
print(f"written: {out}")
print(f"persons={len(persons)} unions={len(unions)} links={len(links)} sources={len(data['sources'])}")
print(f"male={sum(1 for p in persons if p['sex']=='male')} female={sum(1 for p in persons if p['sex']=='female')}")
print(f"names={sum(len(p['names']) for p in persons)} events={sum(len(p['events']) for p in persons)}")
