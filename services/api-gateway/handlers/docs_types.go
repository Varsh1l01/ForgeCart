package handlers

// Response shapes, used only for the Swagger documentation.

type UserDoc struct {
	ID        string `json:"id" example:"a916da20-a81f-4adb-b576-d139dbb8d242"`
	Email     string `json:"email" example:"jane@example.com"`
	FirstName string `json:"first_name" example:"Jane"`
	LastName  string `json:"last_name" example:"Doe"`
	Role      string `json:"role" example:"customer"`
	CreatedAt string `json:"created_at" example:"2026-12-10T10:00:00Z"`
}

type AuthResponseDoc struct {
	User  UserDoc `json:"user"`
	Token string  `json:"token" example:"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9..."`
}

type ProductDoc struct {
	ID          string  `json:"id" example:"550e8400-e29b-41d4-a716-446655440000"`
	Name        string  `json:"name" example:"Wireless Mouse"`
	Description string  `json:"description" example:"Ergonomic wireless mouse"`
	Price       float64 `json:"price" example:"29.99"`
	ImageURL    string  `json:"image_url" example:"https://example.com/mouse.jpg"`
	Stock       int32   `json:"stock" example:"98"`
	IsActive    bool    `json:"is_active" example:"true"`
	CreatedAt   string  `json:"created_at" example:"2026-12-10T10:00:00Z"`
}

type ProductListDoc struct {
	Products []ProductDoc `json:"products"`
	Total    int32        `json:"total" example:"1"`
}

type StockDoc struct {
	ProductID string `json:"product_id" example:"550e8400-e29b-41d4-a716-446655440000"`
	Available int32  `json:"available" example:"98"`
	Reserved  int32  `json:"reserved" example:"2"`
}

type CartItemDoc struct {
	ProductID string  `json:"product_id" example:"550e8400-e29b-41d4-a716-446655440000"`
	Name      string  `json:"name" example:"Wireless Mouse"`
	Price     float64 `json:"price" example:"29.99"`
	Quantity  int32   `json:"quantity" example:"2"`
	ImageURL  string  `json:"image_url" example:"https://example.com/mouse.jpg"`
}

type CartDoc struct {
	UserID string        `json:"user_id" example:"a916da20-a81f-4adb-b576-d139dbb8d242"`
	Items  []CartItemDoc `json:"items"`
	Total  float64       `json:"total" example:"59.98"`
}

type OrderItemDoc struct {
	ProductID string  `json:"product_id" example:"550e8400-e29b-41d4-a716-446655440000"`
	Name      string  `json:"name" example:"Wireless Mouse"`
	Price     float64 `json:"price" example:"29.99"`
	Quantity  int32   `json:"quantity" example:"2"`
}

type OrderDoc struct {
	ID              string         `json:"id" example:"10f74fbd-4920-402b-a381-0d2b1d8928fd"`
	UserID          string         `json:"user_id" example:"a916da20-a81f-4adb-b576-d139dbb8d242"`
	Status          string         `json:"status" example:"pending" enums:"pending,confirmed,shipped,delivered,cancelled"`
	Items           []OrderItemDoc `json:"items"`
	Total           float64        `json:"total" example:"59.98"`
	CreatedAt       string         `json:"created_at" example:"2026-12-10T10:00:00Z"`
	ShippingAddress string         `json:"shipping_address" example:"221B Baker Street, London"`
}

type OrderListDoc struct {
	Orders []OrderDoc `json:"orders"`
	Total  int32      `json:"total" example:"1"`
}

type PaymentDoc struct {
	ID        string  `json:"id" example:"2feed152-2c05-4f0d-8c1f-bc935144023c"`
	OrderID   string  `json:"order_id" example:"10f74fbd-4920-402b-a381-0d2b1d8928fd"`
	UserID    string  `json:"user_id" example:"a916da20-a81f-4adb-b576-d139dbb8d242"`
	Amount    float64 `json:"amount" example:"59.98"`
	Status    string  `json:"status" example:"pending" enums:"pending,completed,failed"`
	CreatedAt string  `json:"created_at" example:"2026-12-10T10:00:00Z"`
}

type SuccessDoc struct {
	Success bool `json:"success" example:"true"`
}
