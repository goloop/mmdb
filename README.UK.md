[![deps.dev](https://img.shields.io/badge/deps.dev-insights-4c8dbc)](https://deps.dev/go/github.com%2Fgoloop%2Fmmdb) [![Go Reference](https://pkg.go.dev/badge/github.com/goloop/mmdb.svg)](https://pkg.go.dev/github.com/goloop/mmdb) [![License](https://img.shields.io/badge/license-MIT-brightgreen?style=flat)](https://github.com/goloop/mmdb/blob/v1/LICENSE) [![Stay with Ukraine](https://img.shields.io/static/v1?label=Stay%20with&message=Ukraine%20♥&color=ffD700&labelColor=0057B8&style=flat)](https://u24.gov.ua/)

# mmdb

`mmdb` читає бази IP-геолокації у форматі MMDB (`.mmdb`) і відповідає на
питання, яке сервіс ставить найчастіше: з якої країни ця адреса. Також він
читає будь-яке поле запису за шляхом, як-от назву міста.

**Нуль залежностей**: лише стандартна бібліотека.

## Можливості

- **Країна одним викликом** - `Country(addr)` повертає код ISO 3166-1 alpha-2,
  `""` для невідомої адреси й помилку для пошкодженої бази чи поля країни, що
  не є дволітерним кодом.
- **Будь-яке поле за шляхом** - `LookupString(addr, "city", "names", "en")`,
  `LookupStringMap` для назв за мовами, `Lookup` для цілих записів.
- **Відображення в пам'ять** - сторінки підвантажуються за потреби й спільні для
  процесів, що відкрили той самий файл; де відображення недоступне - звичайне
  читання.
- **Захищений декодер** - перевірка меж дерева й даних, виявлення циклів,
  перевірка UTF-8, обмеження глибини, кількості значень і байтів на пошук;
  пошкоджений файл дає помилку, а не падіння чи зациклення, доки відкритий
  файл не змінюють.
- **Усі варіанти** - бази IPv4 та IPv6, записи 24, 28 і 32 біти, IPv4-mapped
  адреси.
- **Паралельність** - один `Reader` обслуговує весь процес; `Close` чекає
  завершення пошуків.

## Встановлення

```shell
go get github.com/goloop/mmdb
```

Потрібен Go 1.24 або новіший.

## Швидкий старт

```go
db, err := mmdb.Open("/var/lib/geoip/City.mmdb")
if err != nil {
	log.Fatal(err)
}
defer db.Close()

code, err := db.Country(netip.MustParseAddr("81.2.69.160"))
switch {
case err != nil:
	// пошкоджена база: пропускати чи блокувати - вирішуєте ви
case code == "":
	// невідоме походження
default:
	fmt.Println(code) // "GB"
}
```

## Інші поля

```go
city, found, err := db.LookupString(addr, "city", "names", "en")
names, found, err := db.LookupStringMap(addr, "city", "names") // map[en:London uk:Лондон ...]
reg, found, err := db.LookupString(addr, "registered_country", "iso_code")
record, found, err := db.Lookup(addr) // map[string]any
```

`found` дорівнює false, коли запису немає або бракує ключа; помилка означає
пошкоджену базу чи значення іншого типу.

## Оновлення бази

Запишіть новий файл поруч зі старим, перейменуйте його поверх старого шляху,
відкрийте й замініть reader. Ніколи не обрізайте й не переписуйте відкритий
файл: він відображений у пам'ять.

## Межі

`mmdb` читає бази. Визначення адреси клієнта за проксі, списки дозволу й
блокування та відповідь для невідомої країни лишаються за застосунком. Записувати
бази він не вміє.

## Документація

- Довідник англійською: [DOC.md](DOC.md)
- Довідник українською: [DOC.UK.md](DOC.UK.md)

## Ліцензія

MIT - див. [LICENSE](LICENSE).

## Реліз v1.0.1

Швидший пошук: дерево проходиться без запису шляху.
