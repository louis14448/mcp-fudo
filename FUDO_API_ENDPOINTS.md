# FUDO API — Endpoints JSON

Base URL : `https://api.fu.do`  
Auth : `Authorization: Bearer <token>` (JWT obtenu via POST `/authenticate`)

---

## Authentification

```
POST /authenticate
Body: { "login": "admin@autenticofrenchtacos", "password": "<FUDO_PWD>" }
Response: { "token": "<jwt>" }

GET /account   → valider que le token est encore valide
```

---

## 1. Résumé des ventes — `/sales_summary`

```
GET /sales_summary?dateType=m&dc=0&t1=2026-05-01T04:00:00.000Z&t2=2026-06-01T04:00:00.000Z
```

**Paramètres :**
- `dateType` : `d` (jour) / `w` (semaine) / `m` (mois)
- `dc` : 0
- `t1` / `t2` : intervalle ISO 8601 (timezone -04:00 Santiago)

**Réponse :**
```json
{
  "canceledAdditions": { "count": "88.0", "amount": "612650.0" },
  "payments": [
    { "paymentTypeId": 1, "amount": "463653.0" },
    { "paymentTypeId": 4, "amount": "13019200.0" }
  ],
  "rooms": [
    { "id": 1, "amount": "2065890.5" },
    { "id": 2, "amount": "10346225.0" },
    { "id": null, "amount": "13554970.0" }
  ],
  "totals": [
    { "saleTypeId": 1, "amount": "12412115.5" },
    { "saleTypeId": 3, "amount": "11831400.0" },
    { "saleTypeId": 4, "amount": "1723570.0" }
  ],
  "salesCount": 1561,
  "salesCountsWithConfirmedAdditions": 1526,
  "peopleWithConfirmedAdditions": 1142,
  "totalTips": 1196257.8,
  "totalShippingCosts": 0.0,
  "totalServiceCosts": 0.0
}
```

---

## 2. Propinas détaillées — `/tips`

```
GET /tips?dateType=m&dc=0&t1=2026-05-01T04:00:00.000Z&t2=2026-06-01T04:00:00.000Z
```

**Réponse :** dict indexé par tipId, chaque tip contient la vente complète embarquée :
```json
{
  "50791": {
    "id": 50791,
    "amount": "4365.0",
    "canceled": null,
    "paymentTypeId": 4,
    "createdAt": "2026-05-27T22:30:02-04:00",
    "sale": {
      "id": 151821,
      "cashRegisterId": 3,
      "createdAt": "2026-05-27T20:36:28-04:00",
      "closedAt": "2026-05-27T22:30:02-04:00",
      "saleTypeId": 1,
      "saleStateId": 3,
      "tableId": 22,
      "people": 3,
      "guestId": null,
      "userId": null,
      "comment": null,
      "discounts": [],
      "shippingCosts": [],
      "additions": [
        { "id": 800474, "productId": 19, "count": 1.0, "price": 6950.0, "canceled": null, "paid": true, "comment": null }
      ]
    }
  }
}
```

---

## 3. Résumé des propinas — `/tips_summary`

```
GET /tips_summary?dateType=m&dc=0&t1=2026-05-01T04:00:00.000Z&t2=2026-06-01T04:00:00.000Z
```

**Réponse :**
```json
{ "tipsCount": 473, "total": "1196257.8" }
```

---

## 4. Clôtures de caisse — `/cash_counts`

```
GET /cash_counts
```

**Réponse :** dict indexé par cashCountId :
```json
{
  "4275": {
    "id": 4275,
    "cashRegisterId": 3,
    "createdAt": "2026-05-27T12:24:47-04:00",
    "openedAt": "2026-05-27T12:24:31-04:00",
    "closedAt": "2026-05-27T22:33:12-04:00",
    "init": 42450.0,
    "income": 666812.0,
    "realLeftover": 709262.0,
    "fiscalIncome": 0.0,
    "leftoverDetail": { "1": 48050, "4": 628322, "21": 32890, "27": 0 },
    "incomeDetail": {
      "1": { "tip": 1400, "payments": 4200, "cashMovement": null, "currentAccountTransaction": null }
    },
    "comment": null,
    "canceled": null,
    "closedById": 58347,
    "createdById": 58347
  }
}
```

---

## 5. Types de paiement — `/payment_types`

```
GET /payment_types
```

**Mapping complet des IDs :**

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

> ℹ️ Ce référentiel permet de résoudre les `tableId` présents dans les ventes. Les catégories produits sont dans `/product_categories` (section 21), pas ici.

---

## 8. Cuisines — `/kitchens`

```
GET /kitchens
```

**Réponse :**
```json
{
  "1": { "id": 1, "name": "Barra" },
  "2": { "id": 2, "name": "Cocina" },
  "3": { "id": 3, "name": "bar" }
}
```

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

## 10. Caisses — `/cash_registers`

```
GET /cash_registers
```

**Réponse :** (inclus dans `/rooms` ou endpoint séparé)
```json
{
  "1": { "id": 1, "name": "Principal", "active": true },
  "3": { "id": 3, "name": "Servicio", "active": true }
}
```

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

> ⚠️ Nouvelle version API (`v1alpha1`), format **JSON:API**, base URL différente.

```
GET /v1alpha1/expenses/?sort=-createdAt
  &filter[createdAt]=and(gte.2026-05-01T04:00:00Z,lte.2026-06-01T03:59:59Z)
  &page[number]=1&page[size]=50
  &fields[expense]=amount,canceled,createdAt,date,expenseCategory,provider,description,dueDate,paymentDate,paymentMethod,status,payments,recurringExpense
  &fields[provider]=name
  &fields[expenseCategory]=name
  &fields[paymentMethod]=name,code
  &fields[payment]=amount,paid_at,canceled,paymentMethod,cashRegister
  &fields[recurringExpense]=rrule
  &include=provider,expenseCategory,paymentMethod,payments,recurringExpense
```

**Paramètres :**

- `page[number]` / `page[size]` : pagination (max 50 par page)
- `filter[createdAt]` : format `and(gte.DATE,lte.DATE)` en UTC
- `include` : ressources liées à embarquer dans la réponse

**Réponse (format JSON:API) :**
```json
{
  "data": [
    {
      "type": "Expense",
      "id": "13423",
      "attributes": {
        "amount": 66250.0,
        "canceled": null,
        "createdAt": "2026-05-24T19:44:58Z",
        "date": "2026-04-23",
        "description": "",
        "dueDate": null,
        "paymentDate": "2026-04-23",
        "status": "PAID"
      },
      "relationships": {
        "expenseCategory": { "data": { "type": "ExpenseCategory", "id": "3" } },
        "provider":        { "data": { "type": "Provider", "id": "127" } },
        "paymentMethod":   { "data": { "type": "PaymentMethod", "id": "7" } },
        "payments":        { "data": [{ "type": "Payment", "id": "160497" }] },
        "recurringExpense":{ "data": null }
      }
    }
  ],
  "included": [
    { "type": "Provider", "id": "127", "attributes": { "name": "NOM FOURNISSEUR" } },
    { "type": "ExpenseCategory", "id": "3", "attributes": { "name": "NOM CATEGORIE" } },
    { "type": "PaymentMethod", "id": "7", "attributes": { "name": "Transferencia", "code": "transferencia" } },
    { "type": "Payment", "id": "160497", "attributes": { "amount": 66250.0, "paid_at": "...", "canceled": null } }
  ],
  "meta": { "total": 142, "page": 1, "size": 50 }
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
        "createdAt": "and(gte.2026-05-01T04:00:00Z,lte.2026-06-01T03:59:59Z)",
        "dueDate": "and(gte.2019-12-31,lte.2026-05-27)",
        "canceled": "neq.true",
        "status": "eq.UNPAID"
      }
    }
  }
}
```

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
| 31 | REX+ |

## Fournisseurs (`provider`) — extraits du `included`

| id | name |
| -- | ---- |
| 2 | Proveedor Ejemplo |
| 5 | DEL ORIGEN |
| 13 | GAS Metrogas S.A |
| 18 | TRANSBANK |
| 24 | SUSARON |
| 25 | PF |
| 27 | RAPPI |
| 34 | ICB Food service |
| 47 | SODIMAC |
| 66 | EGC FoodService |
| 74 | BOOZ |
| 76 | AGROSAN |
| 80 | UBEREATS |
| 92 | GETJUSTO |
| 96 | LICORES |
| 106 | VERISURE |
| 123 | REX+ |
| 127 | SYT IMPRESORES |
| 133 | Comercial Top Cleanness SPA |
| 152 | SANTANDER |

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
    "name": "Papel Antigrasa",
    "ingredientCategoryId": 20,
    "cost": 49.98,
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


## 14. Fournisseurs — `/providers`

```http
GET /providers
```

**Réponse :** dict indexé par providerId, 163 entrées :
```json
{
  "5": {
    "id": 5,
    "name": "DEL ORIGEN",
    "email": "ventas@delorigen.cl",
    "address": "Cuevas 1602, Santiago, Región Metropolitana",
    "phone": "+562 2605 1178",
    "comment": "PAPAS 11x11 / NUGGETS",
    "active": true,
    "fiscalNumber": "76.141.019-9",
    "currentAccountBalance": 0.0
  }
}
```

---

## 15. Mouvements de stock — `/stock_movements`

```http
GET /stock_movements?t1=2026-05-28T04:00:00.000Z&t2=2026-05-29T04:00:00.000Z
```

**Paramètres :**
- `t1` / `t2` : intervalle ISO 8601 (timezone -04:00 Santiago)

**Réponse :** array trié par date décroissante, chaque mouvement embarque la vente complète :
```json
[
  {
    "id": 1497958,
    "createdAt": "2026-05-27T22:30:30-04:00",
    "eventType": "addition-create",
    "delta": -1.0,
    "resulting": 116.0,
    "productId": 404,
    "ingredientId": null,
    "reason": null,
    "expense": null,
    "comment": null,
    "userId": 58354,
    "sale": {
      "id": 151836,
      "createdAt": "2026-05-27T22:30:29-04:00",
      "closedAt": "2026-05-27T22:58:02-04:00",
      "tableId": null,
      "people": null,
      "guestId": null,
      "userId": null,
      "discounts": [{ "id": 55361, "amount": 3870.0, "canceled": null, "percentage": null }],
      "shippingCosts": [{ "id": 55362, "amount": 0.0, "canceled": null, "applied": null, "percentage": null }],
      "additions": [
        {
          "id": 800540,
          "productId": 466,
          "count": 1.0,
          "price": 5200.0,
          "canceled": null,
          "paid": true,
          "comment": "",
          "comboAdditions": []
        }
      ],
      "payments": [{ "paymentTypeId": 15, "amount": 22780.0 }]
    }
  }
]
```

**`eventType` connus :**
| valeur | signification |
|--------|---------------|
| `addition-create` | vente d'un produit |
| `combo-addition-create` | vente d'un produit via combo |
| `manual` | ajustement manuel |
| `expense-create` | mouvement lié à une dépense |

> ⚠️ `delta` négatif = consommation. `resulting` = stock résultant après mouvement. `ingredientId` renseigné si le mouvement porte sur un ingrédient plutôt qu'un produit.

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
  "151842": {
    "id": 151842,
    "cashRegisterId": 1,
    "createdAt": "2026-05-27T23:53:13-04:00",
    "closedAt": "2026-05-28T00:12:43-04:00",
    "closedById": 55991,
    "saleTypeId": 3,
    "saleStateId": 3,
    "tableId": null,
    "people": null,
    "guestId": null,
    "userId": null,
    "mobileToken": null,
    "comment": "Agrega utensilios, sorbetes, etc.",
    "invoicingStatus": "NOT-INVOICED",
    "saleIdentifierId": null,
    "lastReceipt": null,
    "additions": [
      {
        "id": 800555,
        "productId": 527,
        "count": 1.0,
        "price": 9990.0,
        "canceled": null,
        "cancellationComment": null,
        "paid": true,
        "status": "PENDING",
        "comment": "",
        "createdAt": "2026-05-27T23:53:14-04:00",
        "priceListId": null,
        "discounts": [],
        "comboAdditions": [
          { "id": 721690, "additionId": 800555, "comboGroupId": 165, "productId": 31, "count": 1.0, "price": 0.0, "comment": null }
        ]
      }
    ],
    "discounts": [
      { "id": 55370, "amount": 9990.0, "canceled": null, "applied": true, "percentage": null, "discountTemplate": null }
    ],
    "shippingCosts": [{ "id": 55371, "amount": 0.0, "canceled": null, "applied": null, "percentage": null }],
    "serviceCosts": [],
    "payments": [
      { "id": 160661, "paymentTypeId": 15, "amount": 9990.0, "canceled": null }
    ],
    "tips": [],
    "saleReceipts": [],
    "deliveryData": {
      "type": "pickup",
      "guestName": " Daniel E.",
      "guestPhone": "+56 2 2712 5162 PIN 650 35 003",
      "guestAddress": [],
      "storeName": "Autentiko French Takos",
      "storeId": "e950d233-8046-4ee2-a116-b5d88f7d81a6",
      "estimatedTime": 7,
      "scheduleOrder": false,
      "expectedPayments": [{ "paymentTypeId": 15, "amount": 19980.0, "details": null }]
    },
    "order": {
      "id": 43879,
      "origin": "uber_eats",
      "status": "CONFIRMED",
      "externalId": "768d7fe9-e05a-47ee-b410-01492ecdca39",
      "details": { "sale": { "..." : "..." }, "amount": 9990.0 }
    }
  }
}
```

> ℹ️ `order` est `null` pour les ventes sur place / take away sans plateforme externe. `deliveryData` est `{}` pour les ventes locales. `mobileToken` présent pour les paiements via QR mobile.

---

## 17. Mouvements de caisse — `/cash_movements`

```http
GET /cash_movements?dateType=m&t1=2026-05-01T04:00:00.000Z&t2=2026-06-01T04:00:00.000Z
```

**Paramètres :**
- `dateType` : `d` (jour) / `w` (semaine) / `m` (mois)
- `t1` / `t2` : intervalle ISO 8601 (timezone -04:00 Santiago)

**Réponse :** dict indexé par movementId :
```json
{
  "2179": {
    "id": 2179,
    "cashRegisterId": 3,
    "createdAt": "2026-05-23T20:56:44-04:00",
    "type": "outcome",
    "amount": 2000.0,
    "paymentTypeId": 1,
    "comment": "roman",
    "canceled": true,
    "userId": 58347
  },
  "2175": {
    "id": 2175,
    "cashRegisterId": 1,
    "createdAt": "2026-05-14T17:55:07-04:00",
    "type": "income",
    "amount": 1000.0,
    "paymentTypeId": 1,
    "comment": "Pablo",
    "canceled": null,
    "userId": 58349
  }
}
```

**`type` possibles :** `income` / `outcome`

---

## 18. Clients — `/guests`

```http
GET /guests
```

**Réponse :** dict indexé par guestId :
```json
{
  "67": {
    "id": 67,
    "name": "Camila Díaz Olguín",
    "active": true,
    "phone": "+56982587622",
    "email": null,
    "address": ["Av Pocuro 2485", "52", "Depto", "Providencia"],
    "fiscalNumber": null,
    "fiscalAddress": null,
    "comment": null,
    "paymentTypeId": null,
    "hasCurrentAccount": null,
    "currentAccountBalance": 0.0,
    "discountPercentage": null
  },
  "26": {
    "id": 26,
    "name": "ana rolan PEDIDOSYA",
    "active": false,
    "phone": "998114963",
    "email": "",
    "address": ["Dardignac 28 Depto. 1902B", "1902", "5", "RECOLETA"],
    "fiscalNumber": "23 DE NOVIEMBRE",
    "fiscalAddress": null,
    "comment": "promo black friday M FALAFEL",
    "paymentTypeId": 1,
    "hasCurrentAccount": false,
    "currentAccountBalance": 0.0,
    "discountPercentage": 50.0
  }
}
```

> ℹ️ `address` est un array de 2 à 4 éléments : `[rue, numéro, complément?, quartier?]`. Nombreuses entrées avec des adresses fictives (`"1","1",...`) — données saisies à la va-vite en caisse. `discountPercentage` non null pour les clients avec remise permanente.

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

## 20. Catégories d'ingrédients — `/ingredient_categories`

```http
GET /ingredient_categories
```

**Réponse :** dict indexé par categoryId — résout `ingredientCategoryId` de `/ingredients` :

```json
{
  "14": { "id": 14, "name": "PROTEINAS" },
  "15": { "id": 15, "name": "EXTRA" },
  "16": { "id": 16, "name": "SALSA" },
  "17": { "id": 17, "name": "SUBINGREDIENTES" },
  "18": { "id": 18, "name": "ELEMENTOS TACOS" },
  "19": { "id": 19, "name": "POSTRE" },
  "20": { "id": 20, "name": "EMBALAJE" },
  "21": { "id": 21, "name": "BAR" },
  "22": { "id": 22, "name": "ASEO" },
  "23": { "id": 23, "name": "TABLAS" }
}
```

---

## 21. Catégories produits (détaillées) — `/product_categories`

```http
GET /product_categories
```

> ℹ️ Version enrichie de `/tables` (section 7) — mêmes données + champs menu en ligne, position, cuisine.

**Réponse :** dict indexé par categoryId, entrées dupliquées (catégories parentes ET enfants au même niveau) :

```json
{
  "3": {
    "id": 3,
    "name": "FRENCHTAKOS",
    "parentId": null,
    "kitchenId": 2,
    "position": 100000,
    "preparationTime": null,
    "enableMobile": true,
    "enableOnlineMenu": true,
    "enableQrMenu": true,
    "iconName": null,
    "taxes": [],
    "expressTakeawaySettings": null,
    "subcategories": [
      { "id": 5, "name": "PROTEINAS", "parentId": 3, "kitchenId": 2, "position": 2900000, "enableMobile": true, "enableOnlineMenu": false, "enableQrMenu": true }
    ]
  },
  "8": {
    "id": 8,
    "name": "PICOTEO",
    "parentId": null,
    "kitchenId": 2,
    "position": 300000,
    "iconName": "genericas-entradas",
    "subcategories": [
      { "id": 40, "name": "FRITOS", "parentId": 8 }
    ]
  }
}
```

**Catégories racines (parentId null) :**

| id | name | kitchenId |
| --- | --- | --- |
| 3 | FRENCHTAKOS | 2 |
| 9 | MENU | 2 |
| 8 | PICOTEO | 2 |
| 44 | SALADE | 2 |
| 52 | QUICHE | 2 |
| 45 | TABLAS | 2 |
| 53 | CREPE - GALETTE | 2 |
| 4 | POSTRES | 2 |
| 27 | BEBIDAS | 4 |
| 2 | BAR | null |
| 42 | Pedidos ya | null |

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

