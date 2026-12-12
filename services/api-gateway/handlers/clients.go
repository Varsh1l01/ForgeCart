package handlers

import "github.com/Varsh1l01/ForgeCart/gen"

type Clients struct {
	User      gen.UserServiceClient
	Product   gen.ProductServiceClient
	Cart      gen.CartServiceClient
	Order     gen.OrderServiceClient
	Payment   gen.PaymentServiceClient
	Inventory gen.InventoryServiceClient
}
