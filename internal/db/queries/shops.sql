-- name: CreateShop :one
INSERT INTO shops (
  owner_id,
  name,
  description,
  profile_image_url,
  cover_image_url,
  address_line,
  location,
  service_mode
) VALUES (
  @owner_id,
  @name,
  @description,
  @profile_image_url,
  @cover_image_url,
  @address_line,
  ST_SetSRID(ST_MakePoint(@longitude, @latitude), 4326),
  @service_mode::service_mode
)
RETURNING id;

-- name: CreateShopContact :exec
INSERT INTO shop_contacts (shop_id, type, label, value, sort_order)
VALUES (@shop_id, @contact_type::contact_type, @label, @value, @sort_order);

-- name: CreateShopCategory :exec
INSERT INTO shop_categories (shop_id, category_id)
VALUES (@shop_id, @category_id);

-- name: CreateShopOperatingHour :exec
INSERT INTO shop_operating_hours (shop_id, day_of_week, open_time, close_time, is_closed)
VALUES (@shop_id, @day_of_week, @open_time, @close_time, @is_closed);
