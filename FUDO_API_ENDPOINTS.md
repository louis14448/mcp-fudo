# FUDO API — Endpoints JSON

Base URL : `https://api.fu.do`  
Connexion : `https://auth.fu.do/api`  
Auth : `Authorization: Bearer <token>` (JWT obtenu à la connexion)

> ⚠️ En 2026, FUDO a déplacé la plupart des anciennes routes vers `/v1alpha1`. Les anciennes
> répondent 404. État vérifié le 2026-12-30. Les clients, fournisseurs et montants
> de vente des exemples sont inventés.

| Ancienne route | État | Route actuelle |
| --- | --- | --- |
| `/tips` | 404 | `/v1alpha1/tips` |
| `/tips_summary` | 404 | `POST /v1alpha1/tips/summaries` |
| `/cash_counts` | 404 | `/v1alpha1/cash-counts` |
| `/cash_movements` | 404 | `/v1alpha1/cash-movements` |
| `/stock_movements` | 404 | `/v1alpha1/stock-movements` |
| `/payment_types` | 404 | `/v1alpha1/payment-methods` |
| `/providers` | 404 | `/v1alpha1/providers` |
| `/guests` | 404 | `/v1alpha1/customers` |
| `/kitchens` | 404 | `/v1alpha1/kitchens` |
| `/cash_registers` | 404 | `/v1alpha1/cash-registers` |
| `/product_categories` | 404 | `/v1alpha1/product-categories` |
| `/ingredient_categories` | 404 | `/v1alpha1/ingredient-categories` |
| `/sales_summary`, `/sales`, `/products`, `/ingredients`, `/rooms`, `/tables`, `/combo_groups`, `/price_lists` | répondent encore | — |

---

## Règles communes de `/v1alpha1`

- **Format JSON:API** : `data[]` (`type`, `id` en texte, `attributes`, `relationships`) et `included[]`
  pour les ressources demandées avec `include`.
- **Dates des filtres sans millisecondes** : `2026-05-01T04:00:00Z`. Avec `.000Z`, FUDO répond 400.
- **Filtres** : `and(gte.DATE,lte.DATE)`, `eq.X`, `neq.true`, `is.null`. Les heures des réponses sont en UTC.
  Exception : `date`, `dueDate` et `paymentDate` d'une dépense sont des jours simples (`YYYY-MM-DD`), dans les
  filtres comme dans les réponses.
- **Pagination par curseur** : envoyer `page[after]=` (vide) et `page[size]=500` (maximum utilisé), puis
  reprendre le `page[after]` donné par `links.next`, jusqu'à ce que `links.next` soit absent ou nul.
  Sans `page[after]` dans la requête, la réponse n'a pas de `links` : une liste coupée ne se voit pas.
- **Champs** : `fields[type]=a,b`. Un champ inconnu donne 400. Certaines routes ne donnent presque
  aucun champ si `fields` est absent.

---

## Authentification

```
POST https://auth.fu.do/api
Body: { "login": "<FUDO_LOGIN>", "password": "<FUDO_PWD>" }
Response: { "token": "<jwt>" }
```

---

## 1. Résumé des ventes — `/sales_summary`

```
GET /sales_summary?dateType=m&dc=0&t1=2026-05-01T04:00:00.000Z&t2=2026-06-01T04:00:00.000Z
```

**Paramètres :**
- `dateType` : `d` (jour) / `w` (semaine) / `m` (mois). Accepté, mais ne découpe pas les totaux
- `dc` : 0
- `t1` / `t2` : intervalle ISO 8601 (timezone -04:00 Santiago)

**Réponse :**
```json
{
  "canceledAdditions": { "count": "5.0", "amount": "25000.0" },
  "payments": [
    { "paymentTypeId": 1, "amount": "100000.0" },
    { "paymentTypeId": 4, "amount": "900000.0" }
  ],
  "rooms": [
    { "id": 1, "amount": "200000.0" },
    { "id": 2, "amount": "300000.0" },
    { "id": null, "amount": "500000.0" }
  ],
  "totals": [
    { "saleTypeId": 1, "amount": "500000.0" },
    { "saleTypeId": 3, "amount": "400000.0" },
    { "saleTypeId": 4, "amount": "100000.0" }
  ],
  "salesCount": 100,
  "salesCountsWithConfirmedAdditions": 98,
  "peopleWithConfirmedAdditions": 80,
  "totalTips": 50000.0,
  "totalShippingCosts": 0.0,
  "totalServiceCosts": 0.0
}
```

Une réponse = un seul jeu de totaux pour toute la période. Pour un résumé par mois, l'outil
`get_sales_summary` avec `group_by=month` envoie une requête par mois, plus une pour le total.

**Piste non testée** (code public de l'app web, 2026-12-31) : `POST /v1alpha1/sales/summaries` regroupe par
période en une requête, avec `fields.salesSummary` = `price.sum()`, `saleId.countDistinct()`, `saleTypeId` et
`createdAt.dateTruncDay()`, `dateTruncWeek()` ou `dateTruncMonth()`. Elle ne donne ni les moyens de paiement ni
les propinas, et le fuseau horaire du découpage n'est pas connu.

---

## 2. Propinas détaillées — `/v1alpha1/tips`

```
GET /v1alpha1/tips?filter[createdAt]=and(gte.2026-05-01T04:00:00Z,lte.2026-06-01T03:59:59Z)
  &fields[tip]=amount,createdAt,canceled,paymentMethod,sale
  &fields[paymentMethod]=name&include=paymentMethod&page[size]=500&page[after]=
```

```json
{
  "data": [
    {
      "type": "Tip", "id": "91",
      "attributes": { "amount": 1200.0, "canceled": null, "createdAt": "2026-05-28T02:30:02Z" },
      "relationships": {
        "paymentMethod": { "data": { "type": "PaymentMethod", "id": "4" } },
        "sale": { "data": { "type": "Sale", "id": "8001" } }
      }
    }
  ],
  "included": [{ "type": "PaymentMethod", "id": "4", "attributes": { "name": "Tarjeta demo" } }],
  "links": { "next": null }
}
```

La vente n'est plus embarquée : seulement son id. L'app web filtre aussi sur `filter[sale][closedAt]`.

---

## 3. Résumé des propinas — `POST /v1alpha1/tips/summaries`

Lecture malgré le `POST` : FUDO calcule et n'enregistre rien.

```json
{ "data": { "type": "TipsSummary", "attributes": { "filter": {
  "createdAt": "and(gte.2026-05-01T04:00:00Z,lte.2026-06-01T03:59:59Z)" } } } }
```

**Réponse :** `data.attributes` = `{ "count": 3, "total": 4500.5 }`. Les pourboires annulés
ne sont pas comptés, alors que `/v1alpha1/tips` les liste (`canceled`) : même résultat que la somme de la
liste sans eux. Période sans pourboire : 0.

---

## 4. Clôtures de caisse — `/v1alpha1/cash-counts`

```
GET /v1alpha1/cash-counts?filter[closedAt]=and(gte.2026-05-27T04:00:00Z,lte.2026-05-28T03:59:59Z)
  &fields[cashCount]=canceled,openedAt,closedAt,init,income,expenditure,realLeftover,comment,incomeDetail,leftoverDetail,cashRegister
  &fields[cashRegister]=name&include=cashRegister&sort=-createdAt&page[size]=500&page[after]=
```

- `filter[createdAt]` est refusé (400). `filter[closedAt]=is.null` donne les caisses encore ouvertes.
- `expenditure` est l'ancien `outcome`. `fiscalIncome` n'existe plus.
- Autres champs : `outcomeDetail`, `incomeDetailByDate`, `outcomeDetailByDate`, `createdBy`, `closedBy`.
- `incomeDetail` et `leftoverDetail` sont indexés par id de moyen de paiement ; `incomeDetail` liste tous les
  moyens, même inutilisés (montants nuls).

```json
{
  "type": "CashCount", "id": "500",
  "attributes": {
    "openedAt": "2026-05-27T16:00:00Z", "closedAt": "2026-05-28T02:30:00Z", "canceled": null, "comment": null,
    "init": 10000.0, "income": 20000.0, "expenditure": 1500.0, "realLeftover": 28500.0,
    "incomeDetail": { "1": { "payments": 15000, "tip": 1000 }, "4": { "payments": 4000 } },
    "leftoverDetail": { "1": 24500, "4": 4000 }
  },
  "relationships": { "cashRegister": { "data": { "type": "CashRegister", "id": "3" } } }
}
```

---

## 5. Types de paiement — `/v1alpha1/payment-methods`

```
GET /v1alpha1/payment-methods
```

**Champs :** `active`, `code`, `kind`, `name`, `position` (les ids sont ceux de l'ancienne route).

**Mapping des IDs (relevé avant le déplacement, incomplet) :**

| id | name | code | active |
|----|------|------|--------|
| 1 | Efectivo | cash | ✅ |
| 2 | Cta. Cte. | house-account | ✅ |
| 3 | Tarj. Crédito | credit-card | ❌ |
| 4 | Tarjeta | tarjeta | ✅ |
| 7 | Transferencia | transferencia | ✅ |
| 8 | Amipass | amipass | ✅ |
| 10 | Sodexo | sodexo | ✅ |
| 12 | Bitcoin | bitcoin | ✅ |
| 14 | Online rappi | online rappi | ✅ |
| 15 | Online ubereats | online ubereats | ✅ |
| 20 | Online justo | online justo | ✅ |
| 21 | Nota crédito / robo | nota crédito / robo | ✅ |
| 24 | Online Pedidos Ya | online pedidos ya | ✅ |
| 25 | Efectivo Pedidos Ya | cash | ✅ |
| 26 | Banco de chile descuento | — | ❌ |
| 27 | FudoPagos | fudo_payments | ✅ |

---

## 6. Catalogue produits — `/products`

```
GET /products?a=-1    (a=-1 = tous y compris inactifs)
```

**Réponse :** dict indexé par productId :
```json
{
  "326": {
    "id": 326,
    "name": "PISCO ALTO",
    "price": 4200.0,
    "cost": null,
    "productCategoryId": 38,
    "productTypeId": 1,
    "unitId": 1,
    "kitchenId": null,
    "providerId": null,
    "active": true,
    "sellAlone": true,
    "stockControl": null,
    "stock": null,
    "minStock": null,
    "favourite": null,
    "code": null,
    "description": null,
    "position": 27100000,
    "proportions": [{ "ingredientId": 176, "amount": 0.09 }],
    "productProportions": [],
    "comboGroups": [
      {
        "id": 163,
        "name": "BEBIDA PISCOLA",
        "count": 1.0,
        "minQuantity": 0.0,
        "priceAggregation": "SUM",
        "comboGroupProducts": [
          { "id": 2913, "productId": 351, "price": 0.0, "maxQuantity": 1 }
        ]
      }
    ],
    "enableOnlineMenu": null,
    "enableQrMenu": null,
    "taxId": null,
    "image": null
  }
}
```

---

## 7. Tables physiques — `/tables`

```
GET /tables
```

**Réponse :** dict indexé par tableId — positions des tables dans les salles (plan de salle) :
```json
{
  "1": { "id": 1, "column": 1, "number": 1, "reservations": [], "roomId": 1, "row": 0, "sale": null, "sales": [], "size": "l", "shape": "1" },
  "22": { "id": 22, "column": 1, "number": 21, "reservations": [], "roomId": 2, "row": 6, "sale": null, "sales": [], "size": "l", "shape": "0" }
}
```

**Champs clés :**

- `number` : numéro de table affiché en caisse
- `roomId` : salle (1 = Principal, 2 = Servicio)
- `sale` / `sales` : ventes en cours sur la table (null si libre)
- `column` / `row` : position dans le plan de salle
- `shape` : `"1"` = carré, `"0"` = rond

> ℹ️ Ce référentiel permet de résoudre les `tableId` présents dans les ventes. Les catégories produits sont dans `/v1alpha1/product-categories` (section 21), pas ici.

---

## 8. Cuisines — `/v1alpha1/kitchens`

```
GET /v1alpha1/kitchens
```

**Champs :** `name`, `combinedReceiptPrinting`.

---

## 9. Salles — `/rooms`

```
GET /rooms
```

**Réponse :**
```json
{
  "1": { "id": 1, "name": "Principal", "active": true, "isDefault": true },
  "3": { "id": 3, "name": "Servicio", "active": true, "isDefault": false }
}
```

---

## 10. Caisses — `/v1alpha1/cash-registers`

```
GET /v1alpha1/cash-registers?fields[cashRegister]=name,active,isDefault
```

Sans `fields`, la réponse ne contient que les ids.

---

## Mapping des IDs de référence

### saleTypeId
| id | signification |
|----|---------------|
| 1 | Local (sur place) |
| 3 | Delivery |
| 4 | Take away / Para llevar |

### saleStateId
| id | signification |
|----|---------------|
| 3 | Cerrada (fermée) |

### roomId (Sala)
| id | name |
|----|------|
| 1 | Principal |
| 3 | Servicio |
| null | Delivery / externe |

---

## 11. Dépenses — `/v1alpha1/expenses/`

```
GET /v1alpha1/expenses/?sort=-createdAt
  &filter[date]=and(gte.2026-05-01,lte.2026-05-31)
  &page[size]=500&page[after]=
  &fields[expense]=amount,canceled,createdAt,date,expenseCategory,provider,description,dueDate,paymentDate,paymentMethod,status,payments,recurringExpense
  &fields[provider]=name
  &fields[expenseCategory]=name
  &fields[paymentMethod]=name,code
  &fields[payment]=amount,paid_at,canceled,paymentMethod,cashRegister
  &fields[recurringExpense]=rrule
  &include=provider,expenseCategory,paymentMethod,payments,recurringExpense
```

**Paramètres :**

- `page[size]` / `page[after]` : pagination par curseur (voir les règles communes)
- `filter[date]` : date de la dépense, format `and(gte.YYYY-MM-DD,lte.YYYY-MM-DD)`, sans heure. Utilisé par les outils.
- `filter[createdAt]` : date de saisie dans FUDO, format `and(gte.DATE,lte.DATE)` en UTC, **sans millisecondes** (sinon 400)
- `filter[dueDate]` : date d'échéance, même format que `filter[date]`
- `include` : ressources liées à embarquer dans la réponse

**Réponse (format JSON:API) :**
```json
{
  "data": [
    {
      "type": "Expense",
      "id": "301",
      "attributes": {
        "amount": 50000.0,
        "canceled": null,
        "createdAt": "2026-05-24T19:44:58Z",
        "date": "2026-05-23",
        "description": "",
        "dueDate": null,
        "paymentDate": "2026-05-23",
        "status": "PAID"
      },
      "relationships": {
        "expenseCategory": { "data": { "type": "ExpenseCategory", "id": "3" } },
        "provider":        { "data": { "type": "Provider", "id": "127" } },
        "paymentMethod":   { "data": { "type": "PaymentMethod", "id": "7" } },
        "payments":        { "data": [{ "type": "Payment", "id": "401" }] },
        "recurringExpense":{ "data": null }
      }
    }
  ],
  "included": [
    { "type": "Provider", "id": "127", "attributes": { "name": "NOM FOURNISSEUR" } },
    { "type": "ExpenseCategory", "id": "3", "attributes": { "name": "NOM CATEGORIE" } },
    { "type": "PaymentMethod", "id": "7", "attributes": { "name": "Transferencia", "code": "transferencia" } },
    { "type": "Payment", "id": "401", "attributes": { "amount": 50000.0, "paid_at": "...", "canceled": null } }
  ],
  "links": { "next": null }
}
```

**Statuts possibles (`status`) :** `PAID` / `UNPAID`

---

## 12. Résumé des dépenses — `POST /v1alpha1/expenses/summaries`

```http
POST /v1alpha1/expenses/summaries
Content-Type: application/json

{
  "data": {
    "type": "ExpensesSummary",
    "attributes": {
      "filter": {
        "date": "and(gte.2026-05-01,lte.2026-05-31)",
        "dueDate": "and(gte.2019-12-31,lte.2026-05-27)",
        "canceled": "neq.true",
        "status": "eq.UNPAID"
      }
    }
  }
}
```

**Réponse :** `data.attributes` = `{ "count": 12, "total": 150000, "unpaidTotal": 20000 }`. `data.id` change à chaque appel, même identique.

L'outil `get_expenses_summary` avec `group_by=month` envoie une requête par mois, plus une pour le total.

---

## 12 bis. Dépenses par mois, catégorie et fournisseur — `POST /v1alpha1/expenses/stats`

```http
POST /v1alpha1/expenses/stats
Content-Type: application/json

{
  "data": {
    "type": "ExpensesStats",
    "attributes": {
      "filter": { "date": "and(gte.2026-01-01,lte.2026-03-31)", "canceled": "neq.true" },
      "fields": {
        "expensesStats": ["amount.sum()", "count()", "date.dateTruncMonth()",
          "expenseCategoryId", "expenseCategoryName", "providerId", "providerName"]
      }
    }
  }
}
```

**Réponse :** une ligne par combinaison des champs demandés, sans pagination :

```json
{
  "data": [
    {
      "type": "ExpensesStats",
      "id": "1",
      "attributes": {
        "amountSum": 150000,
        "count": 3,
        "dateDateTruncMonth": "2026-01-01T00:00:00Z",
        "expenseCategoryId": 3,
        "expenseCategoryName": "NOM CATEGORIE",
        "providerId": 127,
        "providerName": "NOM FOURNISSEUR"
      }
    }
  ]
}
```

- Vérifié le 2026-12-31 : sommes égales au détail d'un mois et à `expenses/summaries` sur 3 ans.
- Une dépense sans catégorie a `expenseCategoryId` et `expenseCategoryName` à `null`.
- Un mois sans dépense n'a pas de ligne. Pas de total impayé.
- Vus dans le code public de l'app web, non testés : `date.dateTruncDay()`, `date.dateTruncWeek()`, `financialCategory`.

L'outil `get_expenses_summary` l'utilise avec `group_by=month,category` ou `month,provider`.

---

## Catégories de dépenses (`expenseCategory`) — extraites du `included`

| id | name |
| -- | ---- |
| 2 | PROTEINAS |
| 3 | MANTENCION |
| 6 | GAS |
| 13 | RAPPI |
| 14 | TRANSBANK |
| 22 | BANCO |
| 24 | ALCOHOL |
| 26 | UBEREATS |
| 27 | GETJUSTO |
| 28 | SEGURIDAD |
| 29 | EMBALAJE ACEO |
| 31 | CATEGORIE DEMO |

## Fournisseurs (`provider`)

Les noms sont dans `included`. La route de la liste complète est en section 14.

---

## 13. Ingrédients — `/ingredients`

```http
GET /ingredients
```

**Réponse :** dict indexé par ingredientId, 278 entrées :
```json
{
  "220": {
    "id": 220,
    "name": "Caja demo",
    "ingredientCategoryId": 20,
    "cost": 12.5,
    "stock": 4000.0,
    "minStock": null,
    "stockControl": null,
    "unitId": 1,
    "providerId": 88,
    "shrinkage": null,
    "recipeCardId": null,
    "proportions": [
      { "productId": 470, "amount": 1.0 },
      { "productId": 435, "amount": 1.0 }
    ],
    "ingredientProportions": []
  }
}
```

---


## 14. Fournisseurs — `/v1alpha1/providers`

```
GET /v1alpha1/providers?fields[provider]=name,active,comment,email,phone,address,fiscalNumber,providerHouseAccountBalance
```

**Champs acceptés :** `name`, `email`, `address`, `phone`, `comment`, `active`, `internal`, `providerHouseAccountBalance`
(ancien `currentAccountBalance`), `fiscalNumber`, `financialCategory`, `minOrderAmount`.
Sans `fields`, la réponse ne contient que `name`.

---

## 15. Mouvements de stock — `/v1alpha1/stock-movements`

```
GET /v1alpha1/stock-movements?filter[createdAt]=and(gte.2026-05-27T04:00:00Z,lte.2026-05-28T03:59:59Z)
  &fields[stockMovement]=comment,createdAt,delta,eventType,expense,ingredient,item,product,reason,resulting
  &fields[product]=name&fields[ingredient]=name
  &include=product,ingredient,item,item.sale&sort=-createdAt&page[size]=500&page[after]=
```

- La vente n'est plus embarquée : le mouvement donne `item`, et l'`item` inclus donne `sale`.
- `fields[item]`, `fields[sale]` et `fields[expense]` sont refusés (400).
- Autres filtres de l'app web : `eventType`, `productId`, `ingredientId`.

```json
{
  "type": "StockMovement", "id": "1003",
  "attributes": { "createdAt": "2026-05-28T02:30:30Z", "eventType": "addition-create", "delta": -1.0, "resulting": 116.0, "reason": null, "comment": null },
  "relationships": {
    "product": { "data": { "type": "Product", "id": "404" } },
    "ingredient": { "data": null },
    "item": { "data": { "type": "Item", "id": "601" } },
    "expense": { "data": null }
  }
}
```

---

## 16. Ventes détaillées — `/sales`

```http
GET /sales?dc=0&t1=2026-05-27T04:00:00.000Z&t2=2026-05-28T04:00:00.000Z
```

**Paramètres :**
- `dc` : 0
- `t1` / `t2` : intervalle ISO 8601 (timezone -04:00 Santiago)

**Réponse :** dict indexé par saleId, tickets complets avec lignes, paiements et infos livraison :
```json
{
  "9001": {
    "id": 9001,
    "cashRegisterId": 1,
    "createdAt": "2026-05-27T23:53:13-04:00",
    "closedAt": "2026-05-28T00:12:43-04:00",
    "closedById": 71,
    "saleTypeId": 3,
    "saleStateId": 3,
    "tableId": null,
    "people": null,
    "guestId": null,
    "userId": null,
    "mobileToken": null,
    "comment": "comentario demo",
    "invoicingStatus": "NOT-INVOICED",
    "saleIdentifierId": null,
    "lastReceipt": null,
    "additions": [
      {
        "id": 9101,
        "productId": 527,
        "count": 1.0,
        "price": 7000.0,
        "canceled": null,
        "cancellationComment": null,
        "paid": true,
        "status": "PENDING",
        "comment": "",
        "createdAt": "2026-05-27T23:53:14-04:00",
        "priceListId": null,
        "discounts": [],
        "comboAdditions": [
          { "id": 9201, "additionId": 9101, "comboGroupId": 165, "productId": 31, "count": 1.0, "price": 0.0, "comment": null }
        ]
      }
    ],
    "discounts": [
      { "id": 9301, "amount": 7000.0, "canceled": null, "applied": true, "percentage": null, "discountTemplate": null }
    ],
    "shippingCosts": [{ "id": 9302, "amount": 0.0, "canceled": null, "applied": null, "percentage": null }],
    "serviceCosts": [],
    "payments": [
      { "id": 9401, "paymentTypeId": 15, "amount": 7000.0, "canceled": null }
    ],
    "tips": [],
    "saleReceipts": [],
    "deliveryData": {
      "type": "pickup",
      "guestName": "Cliente Demo",
      "guestPhone": "+56 2 0000 0000",
      "guestAddress": [],
      "storeName": "Local Demo",
      "storeId": "00000000-0000-4000-8000-000000000001",
      "estimatedTime": 7,
      "scheduleOrder": false,
      "expectedPayments": [{ "paymentTypeId": 15, "amount": 14000.0, "details": null }]
    },
    "order": {
      "id": 9501,
      "origin": "uber_eats",
      "status": "CONFIRMED",
      "externalId": "00000000-0000-4000-8000-000000000002",
      "details": { "sale": { "..." : "..." }, "amount": 7000.0 }
    }
  }
}
```

> ℹ️ `order` est `null` pour les ventes sur place / take away sans plateforme externe. `deliveryData` est `{}` pour les ventes locales. `mobileToken` présent pour les paiements via QR mobile.

---

## 17. Mouvements de caisse — `/v1alpha1/cash-movements`

```
GET /v1alpha1/cash-movements?filter[createdAt]=and(gte.2026-05-01T04:00:00Z,lte.2026-06-01T03:59:59Z)
  &fields[cashMovement]=amount,movementType,comment,createdAt,canceled,cashRegister,paymentMethod,createdBy
  &sort=-createdAt&page[size]=500&page[after]=
```

**`movementType`** (ancien `type`) : `income` / `outcome`. Relations : `cashRegister`, `paymentMethod`, `createdBy`.

---

## 18. Clients — `/v1alpha1/customers`

```
GET /v1alpha1/customers?sort=id&page[size]=500&page[after]=
  &fields[customer]=active,address,comment,createdAt,discountPercentage,email,fiscalAddress,houseAccountBalance,houseAccountEnabled,name,paymentMethod,phone,vatNumber
```

| Ancien champ | Champ actuel |
| --- | --- |
| `fiscalNumber` | `vatNumber` |
| `hasCurrentAccount` | `houseAccountEnabled` |
| `currentAccountBalance` | `houseAccountBalance` |
| `paymentTypeId` | relation `paymentMethod` |

`address` est maintenant un texte, plus un tableau. `discountPercentage` : remise permanente du client.

---

## 19. Groupes de combos — `/combo_groups`

```http
GET /combo_groups
```

**Réponse :** dict indexé par comboGroupId — table de référence des groupes d'options/modificateurs de produits :

```json
{
  "32": {
    "id": 32,
    "name": "SALSA TAKOS X3",
    "count": 3.0,
    "minQuantity": 0.0,
    "title": null,
    "priceAggregation": "SUM",
    "productId": 140,
    "associatedProducts": [
      { "id": 21, "name": "TAKOS XL" },
      { "id": 20, "name": "TAKOS L" }
    ],
    "comboGroupProducts": [
      { "id": 2935, "productId": 13, "price": 0.0, "maxQuantity": 3 },
      { "id": 2944, "productId": 255, "price": 600.0, "maxQuantity": 3 }
    ]
  }
}
```

**Champs clés :**

- `count` : nombre d'options sélectionnables (ex: 3 sauces pour un TAKOS XL)
- `minQuantity` : nombre minimum obligatoire (0 = optionnel)
- `associatedProducts` : produits auxquels ce groupe est rattaché
- `comboGroupProducts` : options disponibles — `price > 0` = supplément
- `priceAggregation` : toujours `"SUM"` (les suppléments s'additionnent)

> ℹ️ Ce référentiel permet de résoudre les `comboGroupId` présents dans les `comboAdditions` des ventes.

---

## 20. Catégories d'ingrédients — `/v1alpha1/ingredient-categories`

```
GET /v1alpha1/ingredient-categories
```

**Champ :** `name`. Résout `ingredientCategoryId` de `/ingredients`.

---

## 21. Catégories de produits — `/v1alpha1/product-categories`

```
GET /v1alpha1/product-categories
```

**Champs :** `name`, `position`, `preparationTime`, `iconName`, `enableMobile`, `enableOnlineMenu`, `enableQrMenu`,
`visualizationSettings`. Relations : `parentCategory` (ancien `parentId`) et `kitchen`.
Liste plate : les sous-catégories sont au même niveau, il n'y a plus de `subcategories`.

---

## 22. Listes de prix — `/price_lists`

```http
GET /price_lists?a=-1    (a=-1 = toutes y compris inactives)
```

**Réponse :** dict indexé par priceListId — tarifications spéciales (happy hour, promos, livraison) :

```json
{
  "9": {
    "id": 9,
    "name": "CHUPITO JUEVES",
    "active": true,
    "priceListProducts": [
      { "id": 124, "productId": 363, "priceListId": 9, "price": 1000.0 }
    ],
    "config": {
      "activeTimes": [
        { "days": [4], "startTime": "1970-01-01T21:00:00.000Z", "endTime": "1970-01-02T02:59:00.000Z" }
      ],
      "saleTypeIds": [1]
    }
  },
  "12": {
    "id": 12,
    "name": "POSTRE DOMINGO",
    "active": false,
    "priceListProducts": [
      { "id": 144, "productId": 33, "priceListId": 12, "price": 4160.0 }
    ],
    "config": {
      "activeTimes": [{ "days": [0], "startTime": "1970-01-01T15:30:00.000Z", "endTime": "1970-01-01T22:00:00.000Z" }],
      "saleTypeIds": [1],
      "selectedChannel": "local"
    }
  }
}
```

**`config.days` :** convention JS — 0=dim, 1=lun, 2=mar, 3=mer, 4=jeu, 5=ven, 6=sam

**Listes actives :**

| id | name | jours |
| --- | --- | --- |
| 9 | CHUPITO JUEVES | jeudi |

---

